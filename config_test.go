package main

import (
	"reflect"
	"testing"

	"github.com/BurntSushi/toml"
)

func TestExcludeProjectsConfig(t *testing.T) {
	var c config
	_, err := toml.Decode("[servers.example]\nExcludeProjects = [\"Test*\", \"Testers\"]", &c)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Test*", "Testers"}
	if got := c.Servers["example"].ExcludeProjects; !reflect.DeepEqual(got, want) {
		t.Errorf("ExcludeProjects = %v, want %v", got, want)
	}
}
