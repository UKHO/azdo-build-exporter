package azdo

import (
	"encoding/json"
	"fmt"
	"io/ioutil"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/cenkalti/backoff"

	log "github.com/sirupsen/logrus"
)

type AzDoClient struct {
	Client            *http.Client
	ApiVersion        string
	Name              string
	Address           string
	DefaultCollection string
	Projects          []string
	ExcludeProjects   []string
	AccessToken       string
}

func (az *AzDoClient) GetProjects() ([]Project, error) {
	log.WithFields(log.Fields{"serverName": az.Name}).Info("Get Projects")

	if len(az.Projects) != 0 {
		log.WithFields(log.Fields{"serverName": az.Name, "config": len(az.Projects)}).Info("Use Config for Projects")
		var projects = []Project{}
		for _, i := range az.Projects {
			var project = Project{Id: i, Name: i}
			projects = append(projects, project)
		}
		return az.filterProjects(projects)
	}

	var url = az.buildURL("_apis/projects?api-version=")

	if len(az.ApiVersion) != 0 {
		url = url + az.ApiVersion
	} else {
		url = url + "6.0"
	}

	req, err := http.NewRequest("GET", url, nil)

	req.SetBasicAuth("", az.AccessToken)

	responseData, err := az.makeRequest(req)

	if err != nil {
		return []Project{}, err
	}

	are := projectResponseEnvelope{}
	err = json.Unmarshal(responseData, &are)
	if err != nil {
		return []Project{}, err
	}

	return az.filterProjects(are.Projects)
}

func (az *AzDoClient) filterProjects(projects []Project) ([]Project, error) {
	if len(az.ExcludeProjects) == 0 {
		return projects, nil
	}

	patterns := make([]*regexp.Regexp, 0, len(az.ExcludeProjects))
	for _, exclusion := range az.ExcludeProjects {
		parts := strings.Split(exclusion, "*")
		for i, part := range parts {
			parts[i] = regexp.QuoteMeta(part)
		}
		pattern, err := regexp.Compile(`(?i)\A` + strings.Join(parts, `(?s:.*)`) + `\z`)
		if err != nil {
			return nil, fmt.Errorf("invalid project exclusion %q: %w", exclusion, err)
		}
		patterns = append(patterns, pattern)
	}

	filtered := make([]Project, 0, len(projects))
	for _, project := range projects {
		excluded := false
		for _, pattern := range patterns {
			if pattern.MatchString(project.Name) {
				excluded = true
				break
			}
		}
		if !excluded {
			filtered = append(filtered, project)
		}
	}
	return filtered, nil
}

func (az *AzDoClient) GetBuilds(projectName string, after time.Time) (finishedBuilds, currentBuilds []Build, err error) {

	log.WithFields(log.Fields{"serverName": az.Name, "project": projectName}).Info("Get Builds")

	var url = az.buildURL(projectName + "/_apis/build/builds?api-version=")

	if len(az.ApiVersion) != 0 {
		url = url + az.ApiVersion
	} else {
		url = url + "6.0"
	}

	log.WithFields(log.Fields{"serverName": az.Name, "project": projectName}).Info(url)

	req, err := http.NewRequest("GET", url, nil)

	req.SetBasicAuth("", az.AccessToken)

	responseData, err := az.makeRequest(req)

	if err != nil {
		log.Error(err)
		return []Build{}, []Build{}, err
	}

	are := buildResponseEnvelope{}
	err = json.Unmarshal(responseData, &are)
	if err != nil {
		log.Error(err)
		return []Build{}, []Build{}, err
	}

	var builds = are.Builds
	for _, job := range builds {
		if job.FinishTime.IsZero() {
			currentBuilds = append(currentBuilds, job)
			continue
		}

		if !after.IsZero() {
			if job.FinishTime.After(after) {
				finishedBuilds = append(finishedBuilds, job)
			}
		}
	}

	return finishedBuilds, currentBuilds, nil
}

func (az *AzDoClient) GetBuildTimeline(projectName string, buildID int) ([]TimelineRecord, error) {
	url := az.buildURL(fmt.Sprintf("%s/_apis/build/builds/%d/timeline?api-version=", projectName, buildID))
	if az.ApiVersion != "" {
		url += az.ApiVersion
	} else {
		url += "6.0"
	}

	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth("", az.AccessToken)

	responseData, err := az.makeRequest(req)
	if err != nil {
		return nil, err
	}

	timeline := timelineResponseEnvelope{}
	if err := json.Unmarshal(responseData, &timeline); err != nil {
		return nil, err
	}

	return timeline.Records, nil
}

func (az *AzDoClient) makeRequest(req *http.Request) ([]byte, error) {

	var (
		responseData []byte
		err          error
	)

	b := backoff.NewExponentialBackOff()
	b.MaxElapsedTime = 30 * time.Second

	notify := func(err error, ti time.Duration) {
		log.WithFields(log.Fields{"serverName": az.Name, "URL": req.URL, "error": err}).Warning("Retrying HTTP request")
	}

	retry := func() error {
		responseData, err = az.makeHTTPRequest(req)
		return err
	}

	e := backoff.RetryNotify(retry, b, notify)
	if e != nil {
		return []byte{}, e
	}

	return responseData, nil
}

func (az *AzDoClient) makeHTTPRequest(req *http.Request) ([]byte, error) {

	// Send request
	resp, err := az.Client.Do(req)
	if err != nil {
		return []byte{}, fmt.Errorf("Call to %v failed: %v", req.URL, err)
	}
	defer resp.Body.Close()
	log.WithFields(log.Fields{"serverName": az.Name, "URL": req.URL, "StatusCode": resp.StatusCode}).Trace("Made HTTP request")

	// Read body of response
	responseData, err := ioutil.ReadAll(resp.Body)
	if err != nil {
		return []byte{}, fmt.Errorf("Failed to read body %v", err)
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("Call to %v returned HTTP %s", req.URL, resp.Status)
	}

	log.Debug(string(responseData))

	return responseData, nil
}

func (az *AzDoClient) buildURL(url string) string {
	var baseURL string
	if az.DefaultCollection != "" {
		baseURL = az.Address + "/" + az.DefaultCollection
	} else {
		baseURL = az.Address
	}

	if !strings.HasPrefix(url, "/") {
		url = "/" + url
	}

	return baseURL + url
}
