package telemetry

import (
	"context"
	"os"
	"regexp"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/resource"
)

// Docker bind-mounts /etc/hostname from a directory named by the full
// container ID, even when cgroup v2 hides the ID in a private namespace.
var dockerHostnameMount = regexp.MustCompile(`(?m)^\d+ \d+ \d+:\d+ \S*/containers/([0-9a-f]{64})/hostname /etc/hostname `)

type dockerContainerDetector struct{}

func (dockerContainerDetector) Detect(context.Context) (*resource.Resource, error) {
	mounts, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return resource.Empty(), nil
	}
	if id := dockerContainerID(mounts); id != "" {
		return resource.NewSchemaless(attribute.String("container.id", id)), nil
	}
	return resource.Empty(), nil
}

func dockerContainerID(mounts []byte) string {
	match := dockerHostnameMount.FindSubmatch(mounts)
	if len(match) == 0 {
		return ""
	}
	return string(match[1])
}
