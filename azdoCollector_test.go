package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"ukho.gov.uk/azdo-build-exporter/azdo"
)

func TestCollectSkipsExcludedProjects(t *testing.T) {
	requests := make(chan string, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.URL.Path
		switch r.URL.Path {
		case "/_apis/projects":
			_, _ = w.Write([]byte(`{"value":[{"name":"Testing"},{"name":"Production"}]}`))
		default:
			_, _ = w.Write([]byte(`{"value":[]}`))
		}
	}))
	defer server.Close()

	collector := newAzDoCollector(azdo.AzDoClient{
		Client: server.Client(), Address: server.URL, ExcludeProjects: []string{"test*"},
	})
	reg := prometheus.NewRegistry()
	reg.MustRegister(collector)
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	foundProduction := false
	for _, family := range families {
		if family.GetName() != "azdo_build_count" {
			continue
		}
		for _, metric := range family.Metric {
			for _, label := range metric.Label {
				if label.GetName() == "project" {
					if label.GetValue() != "Production" {
						t.Errorf("unexpected project metric: %q", label.GetValue())
					}
					foundProduction = true
				}
			}
		}
	}
	if !foundProduction {
		t.Error("Production metric not found")
	}
	close(requests)
	for path := range requests {
		if path != "/_apis/projects" && path != "/Production/_apis/build/builds" {
			t.Errorf("unexpected request to %s", path)
		}
	}
}

func TestScrapeBuildsEmitsAgentPerJobWithBuildLabels(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Project/_apis/build/builds":
			now := time.Now().UTC()
			_, _ = fmt.Fprintf(w, `{"count":1,"value":[{"id":42,"buildNumber":"build-42","status":"completed","result":"failed","queueTime":%q,"startTime":%q,"finishTime":%q,"definition":{"id":7,"name":"CI"}}]}`,
				now.Add(-2*time.Minute).Format(time.RFC3339), now.Add(-time.Minute).Format(time.RFC3339), now.Format(time.RFC3339))
		case "/Project/_apis/build/builds/42/timeline":
			_, _ = w.Write([]byte(`{"records":[{"id":"job-1","type":"Job","workerName":"agent-a"},{"id":"task-1","type":"Task","workerName":"agent-a"},{"id":"job-2","type":"Job","workerName":"agent-b"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := azdo.AzDoClient{
		Client:     server.Client(),
		Address:    server.URL,
		ApiVersion: "7.1",
		Name:       "azdo-test",
	}
	collector := newAzDoCollector(client)
	collector.lastScrape = time.Now().Add(-time.Hour)

	contexts, err := collector.scrapeBuilds([]azdo.Project{{Name: "Project"}})
	if err != nil {
		t.Fatalf("scrapeBuilds() error = %v", err)
	}

	var metricContext metricsContext
	for context := range contexts {
		metricContext = context
	}

	if got, want := len(metricContext.BuildAgents), 2; got != want {
		t.Fatalf("got %d build-agent contexts, want %d", got, want)
	}

	wantAgents := map[string]string{"job-1": "agent-a", "job-2": "agent-b"}
	for _, buildAgent := range metricContext.BuildAgents {
		if got, want := buildAgent.BuildID, 42; got != want {
			t.Errorf("build ID = %d, want %d", got, want)
		}
		if got, want := buildAgent.AgentName, wantAgents[buildAgent.JobID]; got != want {
			t.Errorf("agent for job %q = %q, want %q", buildAgent.JobID, got, want)
		}
		if buildAgent.Status != "completed" || buildAgent.Result != "failed" {
			t.Errorf("build status/result = %q/%q, want completed/failed", buildAgent.Status, buildAgent.Result)
		}
	}

	var gotMetric *dto.Metric
	for _, metric := range calculateBuildMetrics(metricContext) {
		metricData := &dto.Metric{}
		if err := metric.Write(metricData); err != nil {
			t.Fatalf("writing metric: %v", err)
		}
		labels := make(map[string]string)
		for _, label := range metricData.GetLabel() {
			labels[label.GetName()] = label.GetValue()
		}
		if labels["AgentName"] == "agent-b" {
			gotMetric = metricData
			break
		}
	}
	if gotMetric == nil {
		t.Fatal("agent info metric for agent-b not found")
	}

	labels := make(map[string]string)
	for _, label := range gotMetric.GetLabel() {
		labels[label.GetName()] = label.GetValue()
	}
	for label, want := range map[string]string{
		"ServerName":   "azdo-test",
		"Project":      "Project",
		"AgentName":    "agent-b",
		"BuildId":      "42",
		"DefinitionId": "7",
		"JobId":        "job-2",
		"status":       "completed",
		"result":       "failed",
	} {
		if got := labels[label]; got != want {
			t.Errorf("label %s = %q, want %q", label, got, want)
		}
	}
	if got := gotMetric.GetGauge().GetValue(); got != 1 {
		t.Errorf("agent info metric value = %v, want 1", got)
	}
}

func TestScrapeBuildsFailsWhenTimelineRequestFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/Project/_apis/build/builds" {
			_, _ = fmt.Fprintf(w, `{"count":1,"value":[{"id":42,"status":"completed","result":"failed","finishTime":%q}]}`, time.Now().UTC().Format(time.RFC3339))
			return
		}
		_, _ = w.Write([]byte(`{"records":[}`))
	}))
	defer server.Close()

	collector := newAzDoCollector(azdo.AzDoClient{
		Client:     server.Client(),
		Address:    server.URL,
		ApiVersion: "7.1",
	})
	collector.lastScrape = time.Now().Add(-time.Hour)

	if _, err := collector.scrapeBuilds([]azdo.Project{{Name: "Project"}}); err == nil {
		t.Fatal("scrapeBuilds() error = nil, want timeline request error")
	}
}
