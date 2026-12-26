package live

import (
	"sync"
	"testing"
	"time"
)

func TestSlowSubscriberIsClosedAndOthersContinue(t *testing.T) {
	h := NewHub()
	slow, fast := h.Subscribe(1), h.Subscribe(3)
	h.Publish(Message{}) // nothing to say
	for i := range 3 {
		h.Publish(Message{Items: []Item{{Seq: int64(i + 1)}}})
	}
	if m, ok := <-slow.C; !ok || m.Items[0].Seq != 1 {
		t.Errorf("first message: %v %v", m, ok)
	}
	if _, ok := <-slow.C; ok {
		t.Error("a subscriber that missed a message must be closed")
	}
	for i := range 3 {
		if m := <-fast.C; m.Items[0].Seq != int64(i+1) {
			t.Errorf("order: %v", m)
		}
	}
	h.Unsubscribe(slow) // twice is harmless
	h.Unsubscribe(fast)
	if h.Len() != 0 {
		t.Errorf("%d subscribers left", h.Len())
	}
}

func TestWake(t *testing.T) {
	h := NewHub()
	a, b := h.Wait("a"), h.Wait("b")
	h.Wake("a", "nobody")
	select {
	case <-a:
	case <-time.After(time.Second):
		t.Fatal("not woken")
	}
	select {
	case <-b:
		t.Error("the wrong key was woken")
	case <-h.Wait("a"):
		t.Error("a new wait must need a new wake-up")
	default:
	}
}

func TestConcurrentUse(t *testing.T) {
	h := NewHub()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 200 {
				s := h.Subscribe(1)
				h.Publish(Message{Kinds: []string{"task"}})
				h.Wait("k")
				h.Wake("k")
				h.Unsubscribe(s)
			}
		})
	}
	wg.Wait()
	if h.Len() != 0 {
		t.Errorf("%d subscribers left", h.Len())
	}
}
