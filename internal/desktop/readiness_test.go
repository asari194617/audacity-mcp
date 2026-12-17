package desktop

import "testing"

type readinessBackend struct {
	*fakeBackend
	opens int
}

func (b *readinessBackend) Open(pid int) (Session, error) {
	b.opens++
	return b.fakeBackend.Open(pid)
}

func TestReadinessChecksPrerequisitesWithoutOpeningAXSession(t *testing.T) {
	f := &readinessBackend{fakeBackend: fixture()}
	c := New(f)
	for _, tt := range []struct {
		trusted       bool
		apps          []Application
		accessibility string
		reason        string
	}{
		{true, f.apps, "granted", ""},
		{false, f.apps, "denied", "accessibility_denied"},
		{true, nil, "granted", "audacity_not_running"},
		{true, []Application{{PID: 42}, {PID: 43}}, "granted", "multiple_audacity_instances"},
	} {
		f.trusted, f.apps = tt.trusted, tt.apps
		data := c.Readiness()
		if data.Accessibility != tt.accessibility || data.Reason != tt.reason || data.RunningInstances == nil ||
			*data.RunningInstances != len(tt.apps) || f.prompted || f.opens != 0 {
			t.Fatalf("unexpected readiness %+v, prompted %v, opens %d", data, f.prompted, f.opens)
		}
	}
	c.mu.Lock()
	data := c.Readiness()
	c.mu.Unlock()
	if data.Reason != "desktop_busy" {
		t.Fatalf("expected a nonblocking status while desktop is busy, got %+v", data)
	}
}
