package localrun

import (
	"strconv"

	"tstorm/internal/telemetry/metrics"
)

type churnSlot struct {
	generation, baseUpdates uint64
}

func (p scrapePlan) ordinal(updates, index uint64) uint64 {
	ordinal := updates / p.series
	if index < updates%p.series {
		ordinal++
	}
	return ordinal
}

// rotate replaces identities in stable catalog order without retaining retired
// series. When more than one rotation elapses, publish only the final state.
func (p scrapePlan) rotate(updates, rotations uint64) error {
	var index uint64
	var labels []metrics.Label
	for _, family := range p.families {
		for i := range family.Points {
			generation := p.ordinal(rotations, index)
			state := &p.churnState[index]
			index++
			if generation == state.generation {
				continue
			}
			point := &family.Points[i]
			labels = point.Series.Labels(labels[:0])
			for j := range labels {
				if labels[j].Name == "generation" {
					labels[j].Value = strconv.FormatUint(generation, 10)
					break
				}
			}
			replacement, err := metrics.NewSeries(family.Family, labels)
			if err != nil {
				return err
			}
			point.Series = replacement
			state.generation = generation
			state.baseUpdates = p.ordinal(updates, index-1)
		}
	}
	return nil
}
