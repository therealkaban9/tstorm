package registry

import (
	"errors"
	"slices"
	"sync"
	"testing"
)

func TestRegistry(t *testing.T) {
	var builder Builder[int, int]
	negative := errors.New("negative input")
	factory := func(value int) (int, error) {
		if value < 0 {
			return 0, negative
		}
		return 2 * value, nil
	}
	for _, name := range []string{"z", "a"} {
		if err := builder.Register(name, factory); err != nil {
			t.Fatal(err)
		}
	}
	if err := builder.Register("a", factory); err == nil {
		t.Fatal("duplicate registration succeeded")
	}
	if err := builder.Register("nil", nil); err == nil {
		t.Fatal("nil factory registration succeeded")
	}

	r := builder.Build()
	if err := builder.Register("later", factory); err != nil {
		t.Fatal(err)
	}
	names := r.Names()
	if !slices.Equal(names, []string{"a", "z"}) {
		t.Fatalf("names = %v", names)
	}
	names[0] = "changed"
	if r.Names()[0] != "a" {
		t.Fatal("caller mutated the registry")
	}
	if _, err := r.New("later", 1); err == nil {
		t.Fatal("builder mutation reached the registry")
	}
	if _, err := r.New("a", -1); !errors.Is(err, negative) {
		t.Fatalf("validation error = %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Go(func() {
			if got, err := r.New("a", i); err != nil || got != 2*i {
				t.Errorf("factory result = %d, %v", got, err)
			}
		})
	}
	wg.Wait()
}
