package main

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	log "github.com/sirupsen/logrus"

	"ukho.gov.uk/azdo-build-exporter/azdo"
)

type azDoCollector struct {
	AzDoClient *azdo.AzDoClient
	lastScrape time.Time
}

func newAzDoCollector(az azdo.AzDoClient) *azDoCollector {
	return &azDoCollector{AzDoClient: &az}
}

func (azc *azDoCollector) Describe(ch chan<- *prometheus.Desc) {
	prometheus.DescribeByCollect(azc, ch)
}

func (azc *azDoCollector) Collect(publishMetrics chan<- prometheus.Metric) {

	start := time.Now()

	projects, err := azc.AzDoClient.GetProjects()

	if err != nil {
		return
	}

	log.WithFields(log.Fields{"serverName": azc.AzDoClient.Name}).Info("Retrieved Projects")

	chanBuilds, err := azc.scrapeBuilds(projects)
	if err != nil {
		log.WithFields(log.Fields{"serverName": azc.AzDoClient.Name}).WithError(err).Error("Failed to scrape builds and timelines")
		return
	}

	chanCalculatedMetrics := azc.calculateMetrics(chanBuilds)

	//Publish the buffered metrics
	for metric := range chanCalculatedMetrics {
		publishMetrics <- metric
	}

	publishMetrics <- prometheus.MustNewConstMetric(
		totalcollectDurationDesc,
		prometheus.GaugeValue,
		time.Since(start).Seconds(),
	)

	azc.lastScrape = time.Now()
}

func (azc *azDoCollector) scrapeBuilds(projects []azdo.Project) (<-chan metricsContext, error) {

	metrics := make(chan metricsContext, len(projects))
	errors := make(chan error, len(projects))

	log.WithFields(log.Fields{"serverName": azc.AzDoClient.Name}).Info("calculateMetrics")
	var wg sync.WaitGroup

	for _, project := range projects {
		wg.Add(1)
		go func(p azdo.Project) {
			defer wg.Done()
			log.Info(p.Name)
			finishedBuilds, currentBuilds, err := azc.AzDoClient.GetBuilds(p.Name, azc.lastScrape)
			if err != nil {
				errors <- fmt.Errorf("get builds for project %q: %w", p.Name, err)
				return
			}

			buildAgents := make([]buildAgentMetricContext, 0)
			for _, build := range finishedBuilds {
				records, err := azc.AzDoClient.GetBuildTimeline(p.Name, build.Id)
				if err != nil {
					errors <- fmt.Errorf("get timeline for project %q build %d: %w", p.Name, build.Id, err)
					return
				}

				for _, record := range records {
					if !strings.EqualFold(record.Type, "Job") || record.WorkerName == "" {
						continue
					}

					buildAgents = append(buildAgents, buildAgentMetricContext{
						BuildID:      build.Id,
						DefinitionID: build.Definition.Id,
						JobID:        record.Id,
						AgentName:    record.WorkerName,
						Status:       build.Status,
						Result:       build.Result,
					})
				}
			}

			metrics <- metricsContext{
				ServerName:  azc.AzDoClient.Name,
				Project:     p,
				Builds:      finishedBuilds,
				Current:     currentBuilds,
				BuildAgents: buildAgents,
			}
		}(project)
	}

	wg.Wait()
	close(metrics)
	close(errors)

	for err := range errors {
		if err != nil {
			return nil, err
		}
	}

	return metrics, nil
}

func (azc *azDoCollector) calculateMetrics(metricsContextChanIn <-chan metricsContext) <-chan prometheus.Metric {
	metrics := make(chan prometheus.Metric)

	go func() {
		for mc := range metricsContextChanIn {

			buildMetrics := calculateBuildMetrics(mc)

			for _, buildMetric := range buildMetrics {
				metrics <- buildMetric
			}
		}
		close(metrics)
	}()
	return metrics
}

// Contains all the information needed to calculate the metrics
type metricsContext struct {
	ServerName  string
	Project     azdo.Project
	Builds      []azdo.Build
	Current     []azdo.Build
	BuildAgents []buildAgentMetricContext
}

type buildAgentMetricContext struct {
	BuildID      int
	DefinitionID int
	JobID        string
	AgentName    string
	Status       string
	Result       string
}
