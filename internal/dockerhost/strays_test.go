package dockerhost

import "testing"

func TestStrays(t *testing.T) {
	c := func(name, project, state string) ContainerSummary {
		cs := ContainerSummary{ID: name + "-id", Names: []string{"/" + name}, Image: "img", State: state, Labels: map[string]string{}}
		if project != "" {
			cs.Labels["com.docker.compose.project"] = project
		}
		return cs
	}
	list := []ContainerSummary{
		c("cf-platform-platform-1", "cf-platform", "running"),
		c("cf-upscaler-upscaler-1", "cf-upscaler", "running"),
		c("cf-ondertitelaar-ondertitelaar-1", "cf-ondertitelaar", "exited"),
		c("clusterforge-master-1", "clusterforge", "running"),
		c("upscaler", "upscaler", "running"),
		c("ondertitelaar", "ondertitelaar", "running"),
		c("platform-app-1", "platform", "exited"),
		c("convertx", "", "exited"),
		c("web-1", "mijnstack", "running"),
	}
	got := Strays(list, []ManagedStack{{Name: "mijnstack"}})
	if len(got) != 4 {
		t.Fatalf("strays %+v", got)
	}
	if got[0].Name != "upscaler" || got[0].Duplicate != "cf-upscaler" {
		t.Fatalf("eerst de dubbele: %+v", got[0])
	}
	for _, s := range got[1:] {
		if s.Duplicate != "" {
			t.Errorf("%s dubbel met %s (cf-ondertitelaar draait niet)", s.Name, s.Duplicate)
		}
	}
	if got[1].Name != "convertx" || got[2].Name != "ondertitelaar" || got[3].Name != "platform-app-1" {
		t.Fatalf("volgorde %+v", got)
	}
}
