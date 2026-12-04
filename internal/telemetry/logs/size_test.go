package logs

import (
	"testing"
	"unicode/utf8"
)

func TestMessageSizer(t *testing.T) {
	for _, test := range []struct {
		name             string
		minimum, maximum int
		mean, median     int
	}{
		{name: "constant", minimum: 24, maximum: 24},
		{name: "uniform", minimum: 128, maximum: 4096},
		{name: "lognormal", minimum: 128, maximum: 4096, mean: 1024, median: 512},
	} {
		t.Run(test.name, func(t *testing.T) {
			sizer, err := NewMessageSizer(test.name, test.minimum, test.maximum, test.mean, test.median)
			if err != nil {
				t.Fatal(err)
			}
			distinct := make(map[int]bool)
			for seq := range uint64(512) {
				size := sizer.Size(1, seq)
				if size < test.minimum || size > test.maximum || size != sizer.Size(1, seq) {
					t.Fatalf("size at sequence %d = %d", seq, size)
				}
				distinct[size] = true
			}
			if test.minimum != test.maximum && len(distinct) < 10 {
				t.Fatalf("only %d distinct sizes", len(distinct))
			}
		})
	}
}

func FuzzSizedMessage(f *testing.F) {
	f.Add("Привет", uint16(3))
	f.Add("hello", uint16(512))
	f.Fuzz(func(t *testing.T, message string, length uint16) {
		if !utf8.ValidString(message) {
			return
		}
		size := int(length) % 4096
		output := SizedMessage([]byte("prefix"), message, size)
		if len(output) != size+len("prefix") || !utf8.Valid(output) {
			t.Fatalf("invalid result of size %d", len(output))
		}
	})
}

func BenchmarkSizedMessage(b *testing.B) {
	buffer := make([]byte, 0, 1024)
	b.ReportAllocs()
	b.SetBytes(1024)
	for b.Loop() {
		buffer = SizedMessage(buffer[:0], "service heartbeat", 1024)
	}
}
