package metrics

import (
	"fmt"
	"slices"
)

// Catalog bounds the number of logical series and assigns observations in
// deterministic round-robin order. Physical sample counts depend on the kind.
type Catalog struct{ series []Series }

func NewCatalog(series []Series, maxActive int) (Catalog, error) {
	if len(series) == 0 || len(series) > maxActive {
		return Catalog{}, fmt.Errorf("invalid number of active series")
	}
	seen := make(map[string]struct{}, len(series))
	families := make(map[string]Family)
	for _, entry := range series {
		if entry.key == "" {
			return Catalog{}, fmt.Errorf("series was not initialized")
		}
		if _, ok := seen[entry.key]; ok {
			return Catalog{}, fmt.Errorf("duplicate series identity")
		}
		if family, ok := families[entry.family.Name]; ok && family != entry.family {
			return Catalog{}, fmt.Errorf("inconsistent metadata for family %q", entry.family.Name)
		}
		families[entry.family.Name] = entry.family
		seen[entry.key] = struct{}{}
	}
	return Catalog{series: slices.Clone(series)}, nil
}

func (c Catalog) Len() int { return len(c.series) }

// At returns the series and its zero-based observation ordinal.
func (c Catalog) At(sequence uint64) (Series, uint64) {
	count := uint64(len(c.series))
	return c.series[sequence%count], sequence / count
}
