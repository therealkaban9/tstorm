package webui

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const zoneCountLabel = "tstorm.io/zone-count"

var zonalRunName = regexp.MustCompile(`^tstorm-z-[a-z2-7]{12}$`)

func validZonalRun(name string) bool { return zonalRunName.MatchString(name) }

type placement struct {
	run, name, zone string
	total           int
}

func parseZones(value string) ([]string, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	zones := strings.Split(value, ",")
	if len(zones) > 5 {
		return nil, fmt.Errorf("at most five Kubernetes zones are supported")
	}
	seen := map[string]bool{}
	for i, zone := range zones {
		zone = strings.TrimSpace(zone)
		name := strings.ToLower(zone)
		if len(name) > 32 || !resourceName.MatchString(name) || seen[name] {
			return nil, fmt.Errorf("invalid or duplicate Kubernetes zone %q", zone)
		}
		seen[name] = true
		zones[i] = zone
	}
	return zones, nil
}

func summarizeZonalRun(name string, jobs []job) run {
	result := jobs[0].summary()
	result.Name = name
	expected, _ := strconv.Atoi(jobs[0].Metadata.Labels[zoneCountLabel])
	succeeded, active, failed := 0, false, false
	for _, j := range jobs {
		member := j.summary()
		result.Jobs = append(result.Jobs, member.Name)
		if member.Created.Before(result.Created) {
			result.Created = member.Created
		}
		switch member.Status {
		case "Succeeded":
			succeeded++
		case "Running":
			active = true
		case "Failed":
			failed = true
		}
	}
	sort.Strings(result.Jobs)
	switch {
	case failed:
		result.Status = "Failed"
	case expected == len(jobs) && succeeded == expected:
		result.Status = "Succeeded"
	case active || succeeded > 0:
		result.Status = "Running"
	default:
		result.Status = "Pending"
	}
	return result
}

func (k *kube) launchZonal(ctx context.Context, scenarioName string, scenario []byte, deadline int) (run, error) {
	create, cancel := context.WithTimeout(ctx, 24*time.Second)
	defer cancel()
	name := "tstorm-z-" + strings.ToLower(rand.Text()[:12])
	result := run{Name: name, Scenario: scenarioName, Status: "Pending", Created: time.Now().UTC(), Mode: "kubernetes"}
	for i, zone := range k.zones {
		jobName := fmt.Sprintf("%s-%s-%d", name, strings.ToLower(zone), i+1)
		result.Jobs = append(result.Jobs, jobName)
		_, err := k.createJob(create, scenarioName, scenario, 1, deadline, placement{run: name, name: jobName, zone: zone, total: len(k.zones)})
		if err != nil {
			// A timed-out POST may have reached the API server. Include its name in cleanup.
			if cleanupErr := k.cleanupZonalJobs(ctx, result.Jobs); cleanupErr != nil {
				return run{}, fmt.Errorf("create zonal run %s in %s: %w (cleanup incomplete: %v)", name, zone, err, cleanupErr)
			}
			return run{}, fmt.Errorf("create zonal run in %s: %w", zone, err)
		}
	}
	return result, nil
}

func (k *kube) cleanupZonalJobs(ctx context.Context, jobs []string) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 6*time.Second)
	defer cancel()
	var failed []error
	for _, name := range jobs {
		_, err := k.request(cleanup, http.MethodDelete, k.jobsPath()+"/"+name, []byte(`{"propagationPolicy":"Background"}`), 1<<20)
		var status kubeStatusError
		if err != nil && (!errors.As(err, &status) || status != http.StatusNotFound) {
			failed = append(failed, fmt.Errorf("delete %s: %w", name, err))
		}
	}
	return errors.Join(failed...)
}
