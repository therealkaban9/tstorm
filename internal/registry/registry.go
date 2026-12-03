package registry

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Factory validates component-specific parameters and constructs the component.
type Factory[P, T any] func(params P) (T, error)

// Builder collects named factories before concurrent discovery and construction.
type Builder[P, T any] struct {
	factories map[string]Factory[P, T]
}

// Register rejects empty names, duplicates and nil factories.
func (b *Builder[P, T]) Register(name string, factory Factory[P, T]) error {
	if name == "" || strings.TrimSpace(name) != name || factory == nil {
		return fmt.Errorf("invalid factory registration %q", name)
	}
	if _, found := b.factories[name]; found {
		return fmt.Errorf("factory %q is already registered", name)
	}
	if b.factories == nil {
		b.factories = make(map[string]Factory[P, T])
	}
	b.factories[name] = factory
	return nil
}

// Build takes a snapshot that is safe to use concurrently. Factories themselves
// must support concurrent calls when invoked by multiple consumers.
func (b *Builder[P, T]) Build() Registry[P, T] {
	return Registry[P, T]{
		factories: maps.Clone(b.factories),
		names:     slices.Sorted(maps.Keys(b.factories)),
	}
}

// Registry is an immutable collection of typed factories.
type Registry[P, T any] struct {
	factories map[string]Factory[P, T]
	names     []string
}

// Names returns a sorted copy of registered names.
func (r Registry[P, T]) Names() []string { return slices.Clone(r.names) }

// New calls the named factory with the supplied parameters.
func (r Registry[P, T]) New(name string, params P) (T, error) {
	var zero T
	factory, found := r.factories[name]
	if !found {
		return zero, fmt.Errorf("unknown factory %q", name)
	}
	value, err := factory(params)
	if err != nil {
		return zero, fmt.Errorf("factory %q: %w", name, err)
	}
	return value, nil
}
