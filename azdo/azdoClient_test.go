package azdo

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestProjectExclusionPatterns(t *testing.T) {
	tests := []struct {
		pattern string
		project string
		exclude bool
	}{
		{pattern: "Test*", project: "test-project", exclude: true},
		{pattern: "Test*", project: "Test", exclude: true},
		{pattern: "Test*", project: "my-test", exclude: false},
		{pattern: "Testers", project: "TESTERS", exclude: true},
		{pattern: "Testers", project: "Testers2", exclude: false},
		{pattern: "*test*", project: "My-Test-Project", exclude: true},
		{pattern: "*-archive", project: "Project-Archive", exclude: true},
		{pattern: "a*b*c", project: "aXbYc", exclude: true},
		{pattern: "Release.v1", project: "ReleaseXv1", exclude: false},
		{pattern: "*", project: "Project", exclude: true},
	}

	for _, tt := range tests {
		t.Run(tt.pattern+"/"+tt.project, func(t *testing.T) {
			client := AzDoClient{ExcludeProjects: []string{tt.pattern}}
			projects, err := client.filterProjects([]Project{{Name: tt.project}})
			if err != nil {
				t.Fatal(err)
			}
			if got := len(projects) == 0; got != tt.exclude {
				t.Errorf("excluded = %v, want %v", got, tt.exclude)
			}
		})
	}
}

func TestGetProjectsAppliesExclusionsToBothSources(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/_apis/projects" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"value":[{"id":"1","name":"Testing"},{"id":"2","name":"TESTERS"},{"id":"3","name":"Testers2"},{"id":"4","name":"Production"}]}`))
	}))
	defer server.Close()

	for _, tt := range []struct {
		name        string
		projects    []string
		exclusions  []string
		wantProject []string
	}{
		{name: "discovered", exclusions: []string{"Testing*", "Testers"}, wantProject: []string{"Testers2", "Production"}},
		{name: "configured", projects: []string{"Testing", "TESTERS", "Testers2", "Production"}, exclusions: []string{"Testing*", "Testers"}, wantProject: []string{"Testers2", "Production"}},
		{name: "no exclusions", projects: []string{"Testing", "Production"}, wantProject: []string{"Testing", "Production"}},
		{name: "exclude all", projects: []string{"Testing", "Production"}, exclusions: []string{"*"}, wantProject: []string{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := AzDoClient{
				Client: server.Client(), Address: server.URL,
				Projects: tt.projects, ExcludeProjects: tt.exclusions,
			}
			projects, err := client.GetProjects()
			if err != nil {
				t.Fatal(err)
			}
			names := make([]string, 0, len(projects))
			for _, project := range projects {
				names = append(names, project.Name)
			}
			if !reflect.DeepEqual(names, tt.wantProject) {
				t.Errorf("project names = %v, want %v", names, tt.wantProject)
			}
		})
	}
}

func TestMakeHTTPRequestReturnsErrorForNonSuccessStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	client := AzDoClient{Client: server.Client()}
	req, err := http.NewRequest(http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatalf("creating request: %v", err)
	}

	if _, err := client.makeHTTPRequest(req); err == nil {
		t.Fatal("makeHTTPRequest() error = nil, want non-success HTTP status error")
	}
}
