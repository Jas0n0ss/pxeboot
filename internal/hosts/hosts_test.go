package hosts

import (
	"path/filepath"
	"testing"
	"time"
)

func TestBookSetListTake(t *testing.T) {
	done := make(chan struct{})
	go func() {
		b := NewBook(filepath.Join(t.TempDir(), "hosts.json"))
		if err := b.Set("aa:bb:cc:dd:ee:ff", "ubuntu-24.04", "", "test", 0); err != nil {
			t.Error(err)
		}
		if len(b.List()) != 1 {
			t.Errorf("want 1 item, got %d", len(b.List()))
		}
		o, ok := b.Take("aa-bb-cc-dd-ee-ff")
		if !ok || o.Slug != "ubuntu-24.04" {
			t.Errorf("take failed: %+v %v", o, ok)
		}
		if b.Clear("aa:bb:cc:dd:ee:ff") {
			t.Errorf("clear should report false when empty")
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("deadlock in hosts.Book")
	}
}
