package telemetry

import (
	"strings"
	"testing"
)

func TestDockerContainerID(t *testing.T) {
	id := strings.Repeat("ab", 32)
	mount := "432 100 8:1 /var/lib/docker/containers/" + id + "/hostname /etc/hostname rw - ext4 /dev/root rw"
	for _, tc := range []struct{ mount, want string }{
		{mount, id},
		{strings.Replace(mount, id, id[:12], 1), ""},
		{strings.Replace(mount, "/etc/hostname", "/etc/hosts", 1), ""},
		{"432 100 8:1 /hostname /etc/hostname rw - ext4 /dev/root rw", ""},
	} {
		if got := dockerContainerID([]byte(tc.mount)); got != tc.want {
			t.Errorf("container ID = %q, want %q for %q", got, tc.want, tc.mount)
		}
	}
}
