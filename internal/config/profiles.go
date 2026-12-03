package config

import (
	"hash/fnv"

	"tstorm/internal/profile"
	"tstorm/internal/scheduler"
)

// BuildProfiles resolves configured rate profiles using the runtime seed.
func BuildProfiles(cfg Scenario) (map[string]scheduler.LoadProfile, error) {
	definitions := make(map[string]profile.Definition, len(cfg.Profiles))
	for name, p := range cfg.Profiles {
		hash := fnv.New64a()
		_, _ = hash.Write([]byte(name)) // hash.Hash.Write cannot fail.
		options := profile.Options{
			Rate: p.Rate, Start: p.Start, End: p.End, Step: p.Step, Min: p.Min, Max: p.Max,
			Baseline: p.Baseline, Peak: p.Peak, Interval: p.Interval, SpikeDuration: p.SpikeDuration,
			Duration: p.Duration, Amplitude: p.Amplitude, Phase: p.Phase, Period: p.Period,
			Warmup: p.Warmup, Steady: p.Steady, Cooldown: p.Cooldown,
			Seed: uint64(cfg.Runtime.Seed) ^ hash.Sum64(), Distribution: p.Distribution, Repeat: p.Repeat,
		}
		def := profile.Definition{Type: p.Type, Options: options}
		for _, stage := range p.Stages {
			def.Stages = append(def.Stages, profile.StageRef{Profile: stage.Profile, Duration: stage.Duration})
		}
		definitions[name] = def
	}
	return profile.Resolve(definitions)
}
