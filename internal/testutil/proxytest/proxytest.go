// Package proxytest levanta proxies HTTP y SOCKS5 locales para tests: cuentan
// los pedidos, pueden exigir usuario/clave y pueden simular un bloqueo (429).
package proxytest

import (
	"bufio"
	"encoding/base64"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
)

// Proxy es un proxy local en marcha.
type Proxy struct {
	URL      string // p. ej. http://127.0.0.1:1234 o socks5://u:p@127.0.0.1:1234
	Requests atomic.Int64
	// Block hace que el proxy HTTP responda 429 a todo (simula bloqueo).
	Block atomic.Bool
	ln    net.Listener
	wg    sync.WaitGroup
}

// Close detiene el proxy.
func (p *Proxy) Close() { p.ln.Close(); p.wg.Wait() }

func listen(t testing.TB) net.Listener {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

// HTTP levanta un proxy HTTP (CONNECT + forward). user/pass vacíos = sin auth.
func HTTP(t testing.TB, user, pass string) *Proxy {
	p := &Proxy{ln: listen(t)}
	auth := ""
	cred := ""
	if user != "" {
		auth = "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
		cred = user + ":" + pass + "@"
	}
	p.URL = "http://" + cred + p.ln.Addr().String()
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.Requests.Add(1)
		if auth != "" && r.Header.Get("Proxy-Authorization") != auth {
			w.Header().Set("Proxy-Authenticate", `Basic realm="test"`)
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		if p.Block.Load() {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if r.Method == http.MethodConnect {
			dst, err := net.Dial("tcp", r.Host)
			if err != nil {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			hj, _ := w.(http.Hijacker)
			conn, _, err := hj.Hijack()
			if err != nil {
				dst.Close()
				return
			}
			conn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
			pipe(conn, dst)
			return
		}
		r.RequestURI = ""
		r.Header.Del("Proxy-Authorization")
		r.Header.Del("Proxy-Connection")
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, vs := range resp.Header {
			for _, v := range vs {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
	})}
	p.wg.Add(1)
	go func() { defer p.wg.Done(); srv.Serve(p.ln) }()
	t.Cleanup(func() { srv.Close(); p.wg.Wait() })
	return p
}

// SOCKS5 levanta un proxy SOCKS5 (CONNECT). user/pass vacíos = sin auth.
func SOCKS5(t testing.TB, user, pass string) *Proxy {
	p := &Proxy{ln: listen(t)}
	cred := ""
	if user != "" {
		cred = user + ":" + pass + "@"
	}
	p.URL = "socks5://" + cred + p.ln.Addr().String()
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		for {
			c, err := p.ln.Accept()
			if err != nil {
				return
			}
			go p.serveSOCKS(c, user, pass)
		}
	}()
	t.Cleanup(func() { p.ln.Close(); p.wg.Wait() })
	return p
}

func (p *Proxy) serveSOCKS(c net.Conn, user, pass string) {
	br := bufio.NewReader(c)
	fail := func() { c.Close() }
	hdr := make([]byte, 2)
	if _, err := io.ReadFull(br, hdr); err != nil || hdr[0] != 5 {
		fail()
		return
	}
	methods := make([]byte, hdr[1])
	io.ReadFull(br, methods)
	if user == "" {
		c.Write([]byte{5, 0})
	} else {
		c.Write([]byte{5, 2})
		v := make([]byte, 2)
		io.ReadFull(br, v)
		u := make([]byte, v[1])
		io.ReadFull(br, u)
		pl := make([]byte, 1)
		io.ReadFull(br, pl)
		pw := make([]byte, pl[0])
		io.ReadFull(br, pw)
		if string(u) != user || string(pw) != pass {
			c.Write([]byte{1, 1})
			fail()
			return
		}
		c.Write([]byte{1, 0})
	}
	req := make([]byte, 4)
	if _, err := io.ReadFull(br, req); err != nil || req[1] != 1 {
		fail()
		return
	}
	var host string
	switch req[3] {
	case 1:
		ip := make([]byte, 4)
		io.ReadFull(br, ip)
		host = net.IP(ip).String()
	case 3:
		l := make([]byte, 1)
		io.ReadFull(br, l)
		h := make([]byte, l[0])
		io.ReadFull(br, h)
		host = string(h)
	case 4:
		ip := make([]byte, 16)
		io.ReadFull(br, ip)
		host = net.IP(ip).String()
	}
	pb := make([]byte, 2)
	io.ReadFull(br, pb)
	addr := net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(pb))))
	p.Requests.Add(1)
	dst, err := net.Dial("tcp", addr)
	if err != nil {
		c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		fail()
		return
	}
	c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	pipe(&bufConn{Conn: c, r: br}, dst)
}

type bufConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufConn) Read(p []byte) (int, error) { return b.r.Read(p) }

func pipe(a, b net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	cp := func(dst, src net.Conn) {
		defer wg.Done()
		io.Copy(dst, src)
		if tc, ok := dst.(interface{ CloseWrite() error }); ok {
			tc.CloseWrite()
		} else {
			dst.Close()
		}
	}
	go cp(a, b)
	go cp(b, a)
	wg.Wait()
	a.Close()
	b.Close()
}
