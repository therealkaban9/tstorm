package webui

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

const serviceAccount = "/var/run/secrets/kubernetes.io/serviceaccount/"
const managedLabel = "tstorm.io/ui"
const runLabel = "tstorm.io/run"
const zoneLabel = "tstorm.io/zone"

type kube struct {
	client                            *http.Client
	base, namespace, tokenFile, image string
	zones                             []string
	nodeWorkload                      string
}

type metadata struct {
	Name    string            `json:"name"`
	UID     string            `json:"uid"`
	Created time.Time         `json:"creationTimestamp"`
	Labels  map[string]string `json:"labels"`
	Owners  []struct {
		UID  string `json:"uid"`
		Kind string `json:"kind"`
	} `json:"ownerReferences"`
}

type job struct {
	Metadata metadata `json:"metadata"`
	Status   struct {
		Active     int `json:"active"`
		Succeeded  int `json:"succeeded"`
		Failed     int `json:"failed"`
		Conditions []struct {
			Type   string `json:"type"`
			Status string `json:"status"`
		} `json:"conditions"`
	} `json:"status"`
}

type run struct {
	Name     string    `json:"name"`
	Scenario string    `json:"scenario"`
	Status   string    `json:"status"`
	Created  time.Time `json:"created"`
	Mode     string    `json:"mode"`
	Jobs     []string  `json:"jobs,omitempty"`
}

func (j job) summary() run {
	state := "Pending"
	if j.Status.Active > 0 {
		state = "Running"
	}
	for _, condition := range j.Status.Conditions {
		if condition.Status == "True" {
			switch condition.Type {
			case "Complete":
				state = "Succeeded"
			case "Failed":
				state = "Failed"
			}
		}
	}
	return run{Name: j.Metadata.Name, Scenario: j.Metadata.Labels["tstorm.io/scenario"], Status: state, Created: j.Metadata.Created, Mode: "kubernetes"}
}

func inCluster(image string) (*kube, error) {
	if strings.TrimSpace(image) == "" {
		return nil, fmt.Errorf("runner image is required in Kubernetes mode")
	}
	ns, err := os.ReadFile(serviceAccount + "namespace")
	if err != nil {
		return nil, fmt.Errorf("read Kubernetes namespace: %w", err)
	}
	ca, err := os.ReadFile(serviceAccount + "ca.crt")
	if err != nil {
		return nil, fmt.Errorf("read Kubernetes CA: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, fmt.Errorf("invalid Kubernetes CA")
	}
	name := strings.TrimSpace(string(ns))
	if !resourceName.MatchString(name) {
		return nil, fmt.Errorf("invalid Kubernetes namespace")
	}
	return &kube{client: &http.Client{Timeout: 8 * time.Second, CheckRedirect: noRedirect, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}}, base: "https://kubernetes.default.svc", namespace: name, tokenFile: serviceAccount + "token", image: image}, nil
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func (k *kube) jobsPath() string { return "/apis/batch/v1/namespaces/" + k.namespace + "/jobs" }
func (k *kube) podsPath() string { return "/api/v1/namespaces/" + k.namespace + "/pods" }

type kubeStatusError int

func (e kubeStatusError) Error() string {
	return fmt.Sprintf("unexpected Kubernetes API response HTTP %d", e)
}

func (k *kube) request(ctx context.Context, method, path string, body []byte, max int64) ([]byte, error) {
	token, err := os.ReadFile(k.tokenFile)
	if err != nil {
		return nil, fmt.Errorf("read Kubernetes token: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, method, k.base+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := k.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }() // Response read errors are handled below.
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, kubeStatusError(resp.StatusCode)
	}
	return boundedRead(resp.Body, max)
}

func (k *kube) jobs(ctx context.Context, selector string) ([]job, error) {
	q := url.Values{"labelSelector": {selector}, "limit": {"100"}}
	data, err := k.request(ctx, "GET", k.jobsPath()+"?"+q.Encode(), nil, 8<<20)
	if err != nil {
		return nil, err
	}
	var list struct {
		Items []job `json:"items"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	return list.Items, nil
}

func (k *kube) list(ctx context.Context) ([]run, error) {
	jobs, err := k.jobs(ctx, managedLabel+"=true")
	if err != nil {
		return nil, err
	}
	runs := make([]run, 0, len(jobs))
	groups := map[string][]job{}
	for _, j := range jobs {
		if name := j.Metadata.Labels[runLabel]; validZonalRun(name) {
			groups[name] = append(groups[name], j)
		} else {
			runs = append(runs, j.summary())
		}
	}
	for name, group := range groups {
		runs = append(runs, summarizeZonalRun(name, group))
	}
	return runs, nil
}

func (k *kube) ownedPods(ctx context.Context, name string) ([]string, error) {
	if validZonalRun(name) {
		jobs, err := k.jobs(ctx, managedLabel+"=true,"+runLabel+"="+name)
		if err != nil {
			return nil, err
		}
		owners := make(map[string]bool, len(jobs))
		for _, j := range jobs {
			if j.Metadata.Labels[managedLabel] == "true" && j.Metadata.Labels[runLabel] == name && j.Metadata.UID != "" {
				owners[j.Metadata.UID] = true
			}
		}
		if len(owners) == 0 {
			return nil, fmt.Errorf("zonal run is unavailable")
		}
		return k.podsFor(ctx, runLabel+"="+name, owners)
	}
	data, err := k.request(ctx, "GET", k.jobsPath()+"/"+name, nil, 1<<20)
	if err != nil {
		return nil, err
	}
	var j job
	if err := json.Unmarshal(data, &j); err != nil {
		return nil, err
	}
	if j.Metadata.Labels[managedLabel] != "true" || j.Metadata.UID == "" {
		return nil, fmt.Errorf("not a UI-managed run")
	}
	return k.podsFor(ctx, "batch.kubernetes.io/job-name="+name, map[string]bool{j.Metadata.UID: true})
}

func (k *kube) podsFor(ctx context.Context, selector string, owners map[string]bool) ([]string, error) {
	q := url.Values{"labelSelector": {selector}}
	data, err := k.request(ctx, "GET", k.podsPath()+"?"+q.Encode(), nil, 4<<20)
	if err != nil {
		return nil, err
	}
	var pods struct {
		Items []struct {
			Metadata metadata `json:"metadata"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &pods); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(pods.Items))
	for _, p := range pods.Items {
		for _, owner := range p.Metadata.Owners {
			if owner.Kind == "Job" && owners[owner.UID] && resourceName.MatchString(p.Metadata.Name) {
				names = append(names, p.Metadata.Name)
				break
			}
		}
	}
	sort.Strings(names)
	return names, nil
}

func (k *kube) logs(ctx context.Context, pod string) ([]byte, error) {
	q := url.Values{"container": {"generator"}, "tailLines": {"200"}, "limitBytes": {"65536"}}
	return k.request(ctx, "GET", k.podsPath()+"/"+pod+"/log?"+q.Encode(), nil, 65536)
}

func (k *kube) launch(ctx context.Context, name string, scenario []byte, replicas, deadline int) (run, error) {
	return k.createJob(ctx, name, scenario, replicas, deadline, placement{})
}

func (k *kube) createJob(ctx context.Context, name string, scenario []byte, replicas, deadline int, place placement) (run, error) {
	labels := map[string]string{managedLabel: "true", "tstorm.io/scenario": name}
	meta := map[string]any{"generateName": "tstorm-ui-", "labels": labels}
	var runID any = map[string]any{"fieldRef": map[string]string{"fieldPath": "metadata.labels['batch.kubernetes.io/job-name']"}}
	runIDKey := "valueFrom"
	if place.zone != "" {
		delete(meta, "generateName")
		meta["name"] = place.name
		labels[runLabel], labels[zoneLabel] = place.run, place.zone
		labels[zoneCountLabel] = strconv.Itoa(place.total)
		runIDKey, runID = "value", place.run
	}
	podSpec := map[string]any{
		"restartPolicy": "Never", "serviceAccountName": "tstorm-runner", "automountServiceAccountToken": false, "terminationGracePeriodSeconds": 30,
		"securityContext": map[string]any{"runAsNonRoot": true, "runAsUser": 65532, "seccompProfile": map[string]any{"type": "RuntimeDefault"}},
		"containers": []any{map[string]any{"name": "generator", "image": k.image,
			"args": []string{"run", "scenario", "--no-banner", "--log-format", "json"},
			"env": []any{
				map[string]string{"name": "TSTORM_CONFIG_BASE64", "value": base64.StdEncoding.EncodeToString(scenario)},
				map[string]any{"name": "TSTORM_TRACE_RUN_ID", runIDKey: runID},
				map[string]any{"name": "TSTORM_TRACE_INSTANCE", "valueFrom": map[string]any{"fieldRef": map[string]string{"fieldPath": "metadata.uid"}}},
			},
			"ports":           []any{map[string]any{"name": "metrics", "containerPort": 9090}},
			"resources":       map[string]any{"requests": map[string]string{"cpu": "250m", "memory": "128Mi"}, "limits": map[string]string{"cpu": "2", "memory": "512Mi"}},
			"securityContext": map[string]any{"allowPrivilegeEscalation": false, "readOnlyRootFilesystem": true, "capabilities": map[string]any{"drop": []string{"ALL"}}},
		}},
	}
	if place.zone != "" || k.nodeWorkload != "" {
		selectors := make(map[string]string, 2)
		if place.zone != "" {
			selectors["topology.kubernetes.io/zone"] = place.zone
		}
		if k.nodeWorkload != "" {
			selectors["workload"] = k.nodeWorkload
			podSpec["tolerations"] = []map[string]string{{
				"key": "workload", "operator": "Equal", "value": k.nodeWorkload, "effect": "NoSchedule",
			}}
		}
		podSpec["nodeSelector"] = selectors
	}
	body, err := json.Marshal(map[string]any{
		"apiVersion": "batch/v1", "kind": "Job",
		"metadata": meta,
		"spec": map[string]any{"parallelism": replicas, "completions": replicas, "backoffLimit": 0, "ttlSecondsAfterFinished": 3600, "activeDeadlineSeconds": deadline,
			"template": map[string]any{"metadata": map[string]any{"labels": labels}, "spec": podSpec},
		},
	})
	if err != nil {
		return run{}, err
	}
	data, err := k.request(ctx, "POST", k.jobsPath(), body, 1<<20)
	if err != nil {
		return run{}, err
	}
	var j job
	if err := json.Unmarshal(data, &j); err != nil {
		return run{}, err
	}
	return j.summary(), nil
}

func boundedRead(r io.Reader, max int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, max+1))
	if err == nil && int64(len(data)) > max {
		err = fmt.Errorf("response exceeds size limit")
	}
	return data, err
}
