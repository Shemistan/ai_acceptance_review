package mask

import "testing"

func TestStrong(t *testing.T) {
	if Display("1234") == "1234" {
		t.Fatal("original number visible")
	}
}
func TestWeak(t *testing.T) {
	if Display("1234") == "" {
		t.Fatal("empty display")
	}
}
