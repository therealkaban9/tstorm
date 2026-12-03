package profile

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"tstorm/internal/scheduler"
)

// StageRef names a local profile and limits its time in a composite cycle.
type StageRef struct {
	Profile  string
	Duration time.Duration
}

type Definition struct {
	Type    string
	Options Options
	Stages  []StageRef
}

// Resolve constructs each named profile once and detects missing or cyclic references.
func Resolve(defs map[string]Definition) (map[string]scheduler.LoadProfile, error) {
	builtins, err := Builtins()
	if err != nil {
		return nil, err
	}
	const maxDepth = 64
	resolved := make(map[string]scheduler.LoadProfile, len(defs))
	depths := make(map[string]int, len(defs))
	visiting := make(map[string]bool, len(defs))
	var build func(string, int) (scheduler.LoadProfile, error)
	build = func(name string, depth int) (scheduler.LoadProfile, error) {
		if depth > maxDepth {
			return nil, fmt.Errorf("profiles.%s: maximum composite depth exceeded", name)
		}
		if p := resolved[name]; p != nil {
			return p, nil
		}
		if visiting[name] {
			return nil, fmt.Errorf("profiles.%s: cyclic profile reference", name)
		}
		def, ok := defs[name]
		if !ok {
			return nil, fmt.Errorf("profiles.%s: unknown reference", name)
		}
		visiting[name] = true
		level := 1
		if len(def.Stages) > 0 {
			if def.Type != "composite" {
				return nil, fmt.Errorf("profiles.%s: stage references require composite", name)
			}
			def.Options.Stages = make([]Stage, 0, len(def.Stages))
			for _, ref := range def.Stages {
				p, err := build(ref.Profile, depth+1)
				if err != nil {
					return nil, err
				}
				level = max(level, depths[ref.Profile]+1)
				if level > maxDepth {
					return nil, fmt.Errorf("profiles.%s: maximum composite depth exceeded", name)
				}
				def.Options.Stages = append(def.Options.Stages, Stage{ref.Duration, p})
			}
		}
		p, err := builtins.New(def.Type, def.Options)
		if err != nil {
			return nil, fmt.Errorf("profiles.%s: %w", name, err)
		}
		resolved[name] = p
		depths[name] = level
		delete(visiting, name)
		return p, nil
	}
	for _, name := range slices.Sorted(maps.Keys(defs)) {
		if _, err := build(name, 1); err != nil {
			return nil, err
		}
	}
	return resolved, nil
}
