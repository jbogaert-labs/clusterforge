package dockerhost

import (
	"sort"
	"strings"
)

// Losse containers naast ClusterForge (plugin losse-containers, 7/12). Op
// een node van een cluster uit een template beheert ClusterForge zelf wat
// er draait: de compose-projecten cf-… (cf-platform, cf-upscaler, …), het
// project clusterforge (bijv. SeaweedFS uit /etc/clusterforge) en de stacks
// van het cluster. Een andere container is een overblijfsel van een oude
// opzet, zoals de stack van vóór het cluster op jbogaertmedia
// (ondertitelaar en upscaler náást cf-ondertitelaar en cf-upscaler, dubbel
// op dezelfde kaart). ClusterForge meldt ze en ruimt ze alleen op na een
// bevestiging (Docker → Losse containers), nooit vanzelf.

// StrayTemplates zijn de templates waarvan ClusterForge elke container op
// de node zelf beheert, met compose-projecten cf-…. Een template voor een
// Docker-host (docker, docker-ha) draait bewust eigen containers en staat
// hier niet in.
var StrayTemplates = map[string]bool{"media-platform": true}

// Stray is één container naast ClusterForge.
type Stray struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Project string `json:"project,omitempty"`
	Image   string `json:"image"`
	State   string `json:"state"`
	Status  string `json:"status"`
	// Duplicate is het project van ClusterForge dat hetzelfde doet en nu
	// draait (cf-<project of naam>): dubbel werk, bijv. op dezelfde GPU.
	Duplicate string `json:"duplicate,omitempty"`
}

// managedProject zegt of een compose-project van ClusterForge is.
func managedProject(project string, stacks []ManagedStack) bool {
	if strings.HasPrefix(project, "cf-") || project == "clusterforge" {
		return true
	}
	for _, st := range stacks {
		if st.Name == project {
			return true
		}
	}
	return false
}

// Strays zoekt de containers naast ClusterForge in een containerlijst.
func Strays(list []ContainerSummary, stacks []ManagedStack) []Stray {
	running := map[string]bool{}
	for _, c := range list {
		if c.State == "running" {
			running[c.Labels["com.docker.compose.project"]] = true
		}
	}
	var out []Stray
	for _, c := range list {
		project := c.Labels["com.docker.compose.project"]
		if managedProject(project, stacks) || c.Labels["com.docker.compose.oneoff"] == "True" {
			continue
		}
		st := Stray{ID: c.ID, Name: c.Name(), Project: project, Image: c.Image, State: c.State, Status: c.Status}
		if c.State == "running" {
			for _, k := range []string{project, c.Name()} {
				if k != "" && running["cf-"+k] {
					st.Duplicate = "cf-" + k
					break
				}
			}
		}
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Duplicate != "") != (out[j].Duplicate != "") {
			return out[i].Duplicate != ""
		}
		return out[i].Name < out[j].Name
	})
	return out
}
