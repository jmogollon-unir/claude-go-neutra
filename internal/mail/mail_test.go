package mail

import (
	"context"
	"sync"
	"testing"
)

func TestMemorySender(t *testing.T) {
	s := &MemorySender{}
	var wg sync.WaitGroup
	for range maxStored + 50 {
		wg.Go(func() {
			if err := s.Send(context.Background(), Message{To: "a@x.example"}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	got := s.Messages()
	if len(got) != maxStored {
		t.Fatalf("mensajes = %d, want %d", len(got), maxStored)
	}
	got[0].To = "otro"
	if s.Messages()[0].To != "a@x.example" {
		t.Fatal("Messages debe devolver una copia")
	}
}
