package profile

import (
	"math"
	"testing"
	"time"

	"tstorm/internal/scheduler"
)

func TestExtendedProfiles(t *testing.T) {
	profiles, err := Resolve(map[string]Definition{
		"sine":   {Type: "sine", Options: Options{Baseline: 10, Amplitude: 5, Period: time.Second}},
		"random": {Type: "random", Options: Options{Min: 5, Max: 15, Interval: 100 * time.Millisecond, Seed: 3}},
		"soak":   {Type: "soak", Options: Options{Rate: 10, Warmup: time.Second, Steady: 2 * time.Second, Cooldown: time.Second}},
		"cycle":  {Type: "composite", Options: Options{Repeat: 2}, Stages: []StageRef{{"sine", time.Second}, {"soak", 4 * time.Second}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sine := profiles["sine"]
	if got := sine.RateAt(250 * time.Millisecond); got != 15 {
		t.Errorf("sine peak = %v", got)
	}
	if got := sine.(scheduler.Integrator).RecordsBetween(230*time.Millisecond, 1230*time.Millisecond); math.Abs(got-10) > 1e-9 {
		t.Errorf("sine one-cycle integral = %v", got)
	}
	random := profiles["random"]
	if a, b := random.RateAt(100*time.Millisecond), random.RateAt(199*time.Millisecond); a != b || a < 5 || a > 15 {
		t.Errorf("random update interval rates = %v, %v", a, b)
	}
	soak := profiles["soak"]
	if got := soak.(scheduler.Integrator).RecordsBetween(0, 4*time.Second); got != 30 {
		t.Errorf("soak integral = %v", got)
	}
	if got := soak.RateAt(3500 * time.Millisecond); got != 5 {
		t.Errorf("soak cooldown = %v", got)
	}
	cycle := profiles["cycle"]
	if got := cycle.(scheduler.Integrator).RecordsBetween(0, 10*time.Second); got != 80 {
		t.Errorf("cycle integral = %v", got)
	}
	if got := cycle.RateAt(10 * time.Second); got != 0 {
		t.Errorf("cycle rate after repeats = %v", got)
	}
}

func TestCompositeCycles(t *testing.T) {
	_, err := Resolve(map[string]Definition{
		"loop": {Type: "composite", Stages: []StageRef{{"loop", time.Second}}},
	})
	if err == nil {
		t.Fatal("self-referencing profile was accepted")
	}
}

func FuzzRandomProfile(f *testing.F) {
	f.Add(uint64(1), uint16(5), uint16(100), uint16(600))
	f.Fuzz(func(t *testing.T, seed uint64, interval, from, length uint16) {
		r, err := newRandom(Options{Min: 2, Max: 8, Seed: seed, Interval: time.Duration(interval) + 1})
		if err != nil {
			t.Fatal(err)
		}
		start := time.Duration(from)
		duration := time.Duration(length) + 1
		records := r.(scheduler.Integrator).RecordsBetween(start, start+duration)
		if mean := records / duration.Seconds(); mean < 2-1e-9 || mean > 8+1e-9 {
			t.Fatalf("random profile mean out of range: %v", mean)
		}
	})
}
