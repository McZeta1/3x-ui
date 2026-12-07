package job

import "testing"

func TestHealthAlertTransitions(t *testing.T) {
	for _, tc := range []struct {
		name      string
		degraded  bool
		healthy   bool
		notify    bool
		recovered bool
	}{
		{"first healthy", false, true, false, false},
		{"first failure", false, false, true, false},
		{"repeated failure", true, false, false, false},
		{"recovery", true, true, true, true},
		{"steady healthy", false, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			degraded, notify, recovered := healthAlertTransition(tc.degraded, tc.healthy)
			if notify != tc.notify || recovered != tc.recovered {
				t.Fatalf("transition = degraded=%v notify=%v recovered=%v", degraded, notify, recovered)
			}
			if tc.healthy && degraded {
				t.Fatal("a healthy sweep left the job degraded")
			}
		})
	}
}
