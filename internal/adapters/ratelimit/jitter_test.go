package ratelimit

import (
	"context"
	"testing"
	"time"
)

type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time { return c.now }

type fakeSleeper struct {
	c     *fakeClock
	slept []time.Duration
}

func (s *fakeSleeper) Sleep(_ context.Context, d time.Duration) error {
	if d > 0 {
		s.slept = append(s.slept, d)
		s.c.now = s.c.now.Add(d)
	}
	return nil
}

func TestJitterSpacing(t *testing.T) {
	c := &fakeClock{now: time.Unix(0, 0)}
	s := &fakeSleeper{c: c}
	j := NewJitter(2*time.Second, 4*time.Second, c, s)
	j.Rand = func() float64 { return 0.5 }
	ctx := context.Background()
	_ = j.Wait(ctx) // primero: sin espera
	if len(s.slept) != 0 {
		t.Fatal("el primer request no espera")
	}
	_ = j.Wait(ctx)
	if len(s.slept) != 1 || s.slept[0] != 3*time.Second {
		t.Fatalf("slept=%v", s.slept)
	}
	c.now = c.now.Add(10 * time.Second) // ya pasó más que el intervalo
	_ = j.Wait(ctx)
	if len(s.slept) != 1 {
		t.Errorf("no debería esperar: %v", s.slept)
	}
	for i := range 100 {
		j.Rand = func() float64 { return float64(i) / 100 }
		if d := j.Next(); d < 2*time.Second || d >= 4*time.Second {
			t.Fatalf("fuera de rango: %v", d)
		}
	}
}

func TestJitterDegenerate(t *testing.T) {
	c := &fakeClock{now: time.Unix(0, 0)}
	j := NewJitter(5*time.Second, time.Second, c, &fakeSleeper{c: c}) // max < min
	if d := j.Next(); d != 5*time.Second {
		t.Errorf("max<min usa min: %v", d)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if err := (None{}).Wait(ctx); err != nil {
		t.Error(err)
	}
	cancel()
	if err := (None{}).Wait(ctx); err == nil {
		t.Error("None respeta la cancelación")
	}
}
