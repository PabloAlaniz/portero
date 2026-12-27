package local

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// Activity es una línea del registro de actividad de una búsqueda.
type Activity struct {
	Text string `json:"text"`
	Warn bool   `json:"warn,omitempty"`
	// At es cuándo pasó (ms desde epoch; lo completa la web si falta).
	At int64 `json:"at"`
}

// Sink recibe el avance de una búsqueda mientras corre. Lo llama el
// Searcher; la web lo manda en vivo al navegador.
type Sink interface {
	// Progress es el estado completo (contadores y la línea "ahora").
	Progress(Progress)
	// Activity agrega una línea al registro.
	Activity(Activity)
	// Wait avisa que el próximo pedido sale en d (cortesía o reintento).
	Wait(d time.Duration, reason string)
}

// Event es un mensaje del stream de una búsqueda (Server-Sent Events).
type Event struct {
	ID   int64
	Kind string // progress | activity | wait | done
	Data any
}

// Tamaños del stream: cuántos eventos se guardan para reconexiones y cuántas
// líneas de actividad se mandan al conectar de cero.
const (
	ringSize      = 256
	snapshotLines = 50
	subBuffer     = 64
)

// hub reparte los eventos de una búsqueda a los navegadores conectados.
// Publicar nunca bloquea: un suscriptor que se atrasa se desconecta y, al
// reconectar con Last-Event-ID, recupera lo que le faltó del buffer.
type hub struct {
	mu   sync.Mutex
	last int64
	ring []Event // los últimos ringSize eventos, en orden
	subs map[chan Event]struct{}
	done bool
}

func newHub() *hub { return &hub{subs: map[chan Event]struct{}{}} }

func (h *hub) publish(kind string, data any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.done {
		return
	}
	h.last++
	ev := Event{ID: h.last, Kind: kind, Data: data}
	h.ring = append(h.ring, ev)
	if len(h.ring) > ringSize {
		h.ring = h.ring[len(h.ring)-ringSize:]
	}
	for ch := range h.subs {
		select {
		case ch <- ev:
		default:
			// Atrasado: se corta y reconecta.
			delete(h.subs, ch)
			close(ch)
		}
	}
	if kind == "done" {
		h.done = true
		for ch := range h.subs {
			delete(h.subs, ch)
			close(ch)
		}
	}
}

// subscribe devuelve lo que el cliente se perdió desde after (o, si no se
// puede saber, gap=true y lo reciente para armar una foto) y un canal con lo
// que venga. Si la búsqueda terminó, ch es nil.
func (h *hub) subscribe(after int64) (missed []Event, gap bool, ch chan Event, cancel func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case after <= 0 || after > h.last:
		gap = true
		missed = append([]Event(nil), h.ring...)
	case len(h.ring) > 0 && after < h.ring[0].ID-1:
		gap = true
		missed = append([]Event(nil), h.ring...)
	default:
		for _, ev := range h.ring {
			if ev.ID > after {
				missed = append(missed, ev)
			}
		}
	}
	if h.done {
		// Siempre se manda el fin: es lo que le dice al navegador que deje
		// de reconectar.
		if n := len(missed); n == 0 || missed[n-1].Kind != "done" {
			missed = append(missed, h.ring[len(h.ring)-1])
		}
		return missed, gap, nil, func() {}
	}
	ch = make(chan Event, subBuffer)
	h.subs[ch] = struct{}{}
	return missed, gap, ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if _, ok := h.subs[ch]; ok {
			delete(h.subs, ch)
			close(ch)
		}
	}
}

func (h *hub) lastID() int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.last
}

// --- datos que viajan al navegador ------------------------------------------

type progressData struct {
	Key            string `json:"key"`
	Pages          int    `json:"pages"`
	Listings       int    `json:"listings"`
	Total          int    `json:"total"`
	Percent        int    `json:"percent"`
	Details        int    `json:"details"`
	DetailsTotal   int    `json:"detailsTotal"`
	DetailsPercent int    `json:"detailsPercent"`
	InDetails      bool   `json:"inDetails"`
	ETA            string `json:"eta"`
	Now            string `json:"now"`
}

func progressOf(p Progress) progressData {
	return progressData{
		Key: p.Key, Pages: p.Pages, Listings: p.Listings, Total: p.Total, Percent: p.Percent(),
		Details: p.Details, DetailsTotal: p.DetailsTotal, DetailsPercent: p.DetailsPercent(),
		InDetails: p.InDetails(), ETA: p.ETA(), Now: p.Now,
	}
}

type waitData struct {
	// Until es cuándo sale el próximo pedido (ms desde epoch): el navegador
	// corre en la misma máquina, así que puede contar para atrás solo.
	Until   int64  `json:"until"`
	Seconds int    `json:"seconds"`
	Reason  string `json:"reason"`
}

type doneData struct {
	// Redirect: a dónde ir si terminó bien; si no, el navegador pide el
	// fragmento de estado (frenada, anti-bot, error).
	Redirect string `json:"redirect,omitempty"`
}

// jobSink publica el avance de un job: actualiza su estado (para quien
// entra a la página después) y lo manda al stream.
type jobSink struct {
	s *Server
	j *job
}

func (k jobSink) Progress(p Progress) {
	k.s.mu.Lock()
	k.j.Progress = p
	k.s.mu.Unlock()
	k.j.hub.publish("progress", progressOf(p))
}

func (k jobSink) Activity(a Activity) {
	if a.At == 0 {
		a.At = time.Now().UnixMilli()
	}
	k.j.hub.publish("activity", a)
}

func (k jobSink) Wait(d time.Duration, reason string) {
	k.j.hub.publish("wait", waitData{
		Until: time.Now().Add(d).UnixMilli(), Seconds: int((d + time.Second/2) / time.Second), Reason: reason,
	})
}

// --- endpoint ---------------------------------------------------------------

const heartbeat = 15 * time.Second

// searchEvents es el stream (SSE) de una búsqueda. Al conectar de cero manda
// una foto (el avance actual, la actividad reciente y la espera en curso);
// al reconectar con Last-Event-ID, solo lo que faltó.
func (s *Server) searchEvents(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	s.mu.Lock()
	j, ok := s.jobs[id]
	var snap Progress
	if ok {
		snap = j.Progress
	}
	s.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	rc := http.NewResponseController(w)
	// La conexión dura lo que la búsqueda: sin deadline de escritura.
	_ = rc.SetWriteDeadline(time.Time{})
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	after, _ := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	missed, gap, ch, cancel := j.hub.subscribe(after)
	defer cancel()
	if gap {
		missed = snapshot(missed, snap, j.hub.lastID())
	}
	for _, ev := range missed {
		if err := writeEvent(w, ev); err != nil {
			return
		}
	}
	if err := rc.Flush(); err != nil || ch == nil {
		return
	}
	tick := time.NewTicker(heartbeat)
	defer tick.Stop()
	for {
		select {
		case ev, open := <-ch:
			if !open {
				return // terminó o se atrasó: el navegador reconecta si hace falta
			}
			if err := writeEvent(w, ev); err != nil {
				return
			}
		case <-tick.C:
			if _, err := fmt.Fprint(w, ": sigo\n\n"); err != nil {
				return
			}
		case <-r.Context().Done():
			return
		case <-s.ctx.Done():
			return
		}
		if err := rc.Flush(); err != nil {
			return
		}
	}
}

// snapshot arma la foto para un navegador que llega de cero: el avance
// actual, las últimas líneas de actividad, la espera en curso (si la última
// novedad fue una espera) y el fin (si terminó).
func snapshot(ring []Event, p Progress, last int64) []Event {
	var acts []Event
	var wait, done *Event
	for i := range ring {
		switch ring[i].Kind {
		case "activity":
			acts = append(acts, ring[i])
		case "wait":
			wait = &ring[i]
		case "done":
			done = &ring[i]
		case "progress":
			// Una novedad posterior a la espera la deja vieja.
			wait = nil
		}
	}
	if len(acts) > snapshotLines {
		acts = acts[len(acts)-snapshotLines:]
	}
	out := make([]Event, 0, len(acts)+3)
	out = append(out, acts...)
	out = append(out, Event{ID: last, Kind: "progress", Data: progressOf(p)})
	if wait != nil {
		out = append(out, Event{ID: last, Kind: "wait", Data: wait.Data})
	}
	if done != nil {
		out = append(out, *done)
	}
	return out
}

func writeEvent(w http.ResponseWriter, ev Event) error {
	b, err := json.Marshal(ev.Data)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", ev.ID, ev.Kind, b)
	return err
}
