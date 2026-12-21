package core

import (
	"errors"
	"fmt"
	"testing"
)

// A target that refuses to create the scratch database is recognised by type,
// not by the words in its message: a reworded wrapper must not turn it back
// into a timeout.
func TestCreateDatabaseRefusalIsTyped(t *testing.T) {
	wrapped := fmt.Errorf("local target: %w", fmt.Errorf("%w: permission denied", ErrCreateDatabase))
	if !errors.Is(wrapped, ErrCreateDatabase) {
		t.Fatalf("a wrapped refusal is not recognised: %v", wrapped)
	}
	other := fmt.Errorf("could not reach the server")
	if errors.Is(other, ErrCreateDatabase) {
		t.Fatal("an unrelated error is recognised as a refusal")
	}
}
