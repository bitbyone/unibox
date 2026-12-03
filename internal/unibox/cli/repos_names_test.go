package cli

import (
	"slices"
	"testing"
)

func TestARepositorysNamesAreItsOwnThenWithTheGroupsOverIt(t *testing.T) {
	t.Parallel()
	for source, want := range map[string][]string{
		"https://gitlab.2n.cz/my2n/og/devices.git": {"devices", "og-devices", "my2n-og-devices", "devices-2"},
		"git@gitlab.2n.cz:my2n/ng/devices.git":     {"devices", "ng-devices", "my2n-ng-devices", "devices-2"},
		"~/workspace/my2n/ng/devices":              {"devices", "ng-devices", "my2n-ng-devices", "workspace-my2n-ng-devices", "devices-2"},
		"https://github.com/acme/Web_App.git":      {"web-app", "acme-web-app", "web-app-2"},
	} {
		got := repoNamesOf(source)
		if !slices.Equal(got[:len(want)], want) {
			t.Errorf("%s: %q", source, got[:len(want)])
		}
	}
}
