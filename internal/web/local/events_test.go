package local

import (
	"testing"
	"time"
)

func TestHubReplaysFromLastEventID(t *testing.T) {
	h := newHub()
	for i := range 5 {
		h.publish("activity", Activity{Text: string(rune('a' + i))})
	}
	missed, gap, ch, cancel := h.subscribe(3)
	defer cancel()
	if gap || len(missed) != 2 || missed[0].ID != 4 || missed[1].ID != 5 || ch == nil {
		t.Fatalf("gap=%v missed=%+v", gap, missed)
	}
	h.publish("progress", progressData{})
	if ev := <-ch; ev.ID != 6 || ev.Kind != "progress" {
		t.Errorf("en vivo: %+v", ev)
	}
}

func TestHubGapWhenBufferOverflowed(t *testing.T) {
	h := newHub()
	for range ringSize + 10 {
		h.publish("activity", Activity{Text: "x"})
	}
	// El 5 ya salió del buffer: no se puede saber qué faltó, va la foto.
	missed, gap, _, cancel := h.subscribe(5)
	defer cancel()
	if !gap || len(missed) != ringSize {
		t.Errorf("gap=%v missed=%d", gap, len(missed))
	}
	// Un id de otra corrida de la app (mayor que el último) también.
	if _, gap, _, c := h.subscribe(10_000); !gap {
		t.Error("id desconocido debería ser gap")
	} else {
		c()
	}
}

func TestHubDropsSlowSubscriberWithoutBlocking(t *testing.T) {
	h := newHub()
	_, _, slow, cancel := h.subscribe(0)
	defer cancel()
	finished := make(chan struct{})
	go func() {
		for range subBuffer + 5 {
			h.publish("activity", Activity{Text: "x"})
		}
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("publicar se bloqueó con un suscriptor lento")
	}
	n := 0
	for range slow {
		n++
	}
	if n != subBuffer {
		t.Errorf("recibió %d antes del corte", n)
	}
}

func TestHubDoneClosesAndIsAlwaysSent(t *testing.T) {
	h := newHub()
	_, _, ch, cancel := h.subscribe(0)
	defer cancel()
	h.publish("done", doneData{Redirect: "/r"})
	if ev := <-ch; ev.Kind != "done" {
		t.Errorf("%+v", ev)
	}
	if _, open := <-ch; open {
		t.Error("el canal debería cerrarse al terminar")
	}
	h.publish("activity", Activity{Text: "tarde"})
	missed, _, ch2, c2 := h.subscribe(h.lastID())
	defer c2()
	if ch2 != nil || len(missed) != 1 || missed[0].Kind != "done" {
		t.Errorf("después del fin: %+v", missed)
	}
}

func TestSnapshot(t *testing.T) {
	ring := []Event{
		{ID: 1, Kind: "activity", Data: Activity{Text: "a"}},
		{ID: 2, Kind: "wait", Data: waitData{Seconds: 5}},
		{ID: 3, Kind: "progress", Data: progressData{}},
		{ID: 4, Kind: "activity", Data: Activity{Text: "b"}},
	}
	got := snapshot(ring, Progress{Listings: 7}, 4)
	if len(got) != 3 || got[0].ID != 1 || got[1].ID != 4 || got[2].Kind != "progress" {
		t.Fatalf("la espera vieja no va: %+v", got)
	}
	if p := got[2].Data.(progressData); p.Listings != 7 {
		t.Errorf("el avance sale del job: %+v", p)
	}
	ring = append(ring, Event{ID: 5, Kind: "wait", Data: waitData{Seconds: 6}})
	got = snapshot(ring, Progress{}, 5)
	if last := got[len(got)-1]; last.Kind != "wait" {
		t.Errorf("la espera en curso va al final: %+v", got)
	}
}
