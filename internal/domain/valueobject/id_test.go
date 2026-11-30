package valueobject

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateID(t *testing.T) {
	valid := []string{"n_abc", "p_123", "pa_ff", "r_m1_import", "c_n_a", "mt_123"}
	for _, id := range valid {
		if err := ValidateID(id); err != nil {
			t.Fatalf("ValidateID(%q) error = %v", id, err)
		}
	}

	invalid := []string{"", ".", "..", "N_ABC", "n-abc", "n/abc", `n\abc`, "n:a", "con", strings.Repeat("a", MaxIDLength+1)}
	for _, id := range invalid {
		if err := ValidateID(id); err == nil {
			t.Fatalf("ValidateID(%q) error = nil, want error", id)
		} else if !errors.Is(err, ErrInvalidID) {
			t.Fatalf("ValidateID(%q) error = %v, want ErrInvalidID", id, err)
		}
	}
}

func TestNewIDUsesPrefixAndValidCharacters(t *testing.T) {
	for _, prefix := range []string{NodeIDPrefix, MediaTaskIDPrefix} {
		id, err := NewID(prefix)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(id, prefix) {
			t.Fatalf("id = %q, want prefix %q", id, prefix)
		}
		if err := ValidateID(id); err != nil {
			t.Fatalf("generated id invalid: %v", err)
		}
		other, err := NewID(prefix)
		if err != nil {
			t.Fatal(err)
		}
		if id == other {
			t.Fatalf("generated duplicate id %q", id)
		}
	}
}

func TestNewIDRejectsEmptyPrefix(t *testing.T) {
	if _, err := NewID(""); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("error = %v, want ErrInvalidID", err)
	}
}

func TestValidateEdgePort(t *testing.T) {
	valid := []string{DefaultEdgePort, "main", "frame_0", "slot-1"}
	for _, port := range valid {
		if err := ValidateEdgePort(port); err != nil {
			t.Fatalf("ValidateEdgePort(%q) error = %v", port, err)
		}
	}

	invalid := []string{"", " ", " default", "default ", ".", "..", "Default", "a/b", `a\b`, "a:b", "con", strings.Repeat("p", MaxIDLength+1)}
	for _, port := range invalid {
		if err := ValidateEdgePort(port); err == nil {
			t.Fatalf("ValidateEdgePort(%q) error = nil, want error", port)
		} else if !errors.Is(err, ErrInvalidID) {
			t.Fatalf("ValidateEdgePort(%q) error = %v, want ErrInvalidID", port, err)
		}
	}
}
