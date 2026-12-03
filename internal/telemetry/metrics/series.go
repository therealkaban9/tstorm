package metrics

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

type Kind string

const (
	CounterKind   Kind = "counter"
	GaugeKind     Kind = "gauge"
	HistogramKind Kind = "histogram"
	SummaryKind   Kind = "summary"
)

type Family struct {
	Name string
	Help string
	Unit string
	Kind Kind
}

type Label struct {
	Name  string
	Value string
}

// Series holds immutable, sorted labels and a collision-free identity key
// based on metric name and labels. Help and unit are family metadata.
type Series struct {
	family Family
	labels []Label
	key    string
}

var (
	metricName = regexp.MustCompile("^[a-zA-Z_:][a-zA-Z0-9_:]*$")
	labelName  = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]*$")
)

func NewSeries(family Family, labels []Label) (Series, error) {
	if err := validateFamily(family); err != nil {
		return Series{}, err
	}
	canonical := slices.Clone(labels)
	slices.SortFunc(canonical, func(a, b Label) int { return strings.Compare(a.Name, b.Name) })
	identity := appendComponent(nil, family.Name)
	for i, label := range canonical {
		if !labelName.MatchString(label.Name) || !utf8.ValidString(label.Value) ||
			strings.HasPrefix(label.Name, "__") ||
			(family.Kind == HistogramKind && label.Name == "le") ||
			(family.Kind == SummaryKind && label.Name == "quantile") {
			return Series{}, fmt.Errorf("invalid or reserved label name or value")
		}
		if i > 0 && canonical[i-1].Name == label.Name {
			return Series{}, fmt.Errorf("duplicate label name")
		}
		identity = appendComponent(identity, label.Name)
		identity = appendComponent(identity, label.Value)
	}
	return Series{family: family, labels: canonical, key: string(identity)}, nil
}

func (s Series) Family() Family { return s.family }
func (s Series) Key() string    { return s.key }

// Labels appends a copy of the sorted label set to dst.
func (s Series) Labels(dst []Label) []Label { return append(dst, s.labels...) }

func validateFamily(family Family) error {
	if !metricName.MatchString(family.Name) || !utf8.ValidString(family.Help) || !utf8.ValidString(family.Unit) {
		return fmt.Errorf("invalid family metadata")
	}
	switch family.Kind {
	case CounterKind, GaugeKind, HistogramKind, SummaryKind:
	default:
		return fmt.Errorf("unsupported metric kind")
	}
	return nil
}

func appendComponent(dst []byte, text string) []byte {
	dst = strconv.AppendInt(dst, int64(len(text)), 10)
	dst = append(dst, ':')
	return append(dst, text...)
}
