package cli

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pipetower/pipetower-cli/internal/fault"
)

// approvalAPI refuses the first start of the run with an approval request, answers it with the
// given decision and starts the run when asked again.
type approvalAPI struct {
	fakeAPI
	decision string
	starts   atomic.Int32
}

func (a *approvalAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/runs" && a.starts.Add(1) == 1:
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"needs an approval","access_request":{"id":"a1","kind":"approval","status":"pending","pending":true,"url":"http://pt.test/access?request=a1"}}`))
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/access-requests/a1":
		_, _ = w.Write([]byte(a.decision))
	default:
		a.fakeAPI.ServeHTTP(w, r)
	}
}

func fastPolling(t *testing.T) {
	previous := accessPollInterval
	accessPollInterval = time.Millisecond
	t.Cleanup(func() { accessPollInterval = previous })
}

func TestARunWithUnapprovedChangesStartsOnceTheyAreApproved(t *testing.T) {
	fastPolling(t)
	api := &approvalAPI{fakeAPI: restrictedAPI(), decision: `{"id":"a1","kind":"approval","status":"approved","pending":false}`}

	out := execute(t, api, "test-token", "workflow", "run", "Deploy App", "--detach")

	if out.code != fault.ExitOK || !strings.Contains(out.stdout, "Started run #r9") || api.starts.Load() != 2 {
		t.Fatalf("exit %d, %d starts\nstdout:\n%s\nstderr:\n%s", out.code, api.starts.Load(), out.stdout, out.stderr)
	}
	if !strings.Contains(out.stderr, "Waiting for approval of the changes of Deploy App in Pipetower: http://pt.test/access?request=a1") {
		t.Errorf("stderr:\n%s", out.stderr)
	}
}

func TestADeniedRunTellsTheNoteAndDoesNotStart(t *testing.T) {
	fastPolling(t)
	api := &approvalAPI{fakeAPI: restrictedAPI(), decision: `{"id":"a1","kind":"approval","status":"denied","pending":false,"note":"Not before the release"}`}

	out := execute(t, api, "test-token", "workflow", "run", "Deploy App", "--detach")

	if out.code != fault.ExitAPI || api.starts.Load() != 1 {
		t.Fatalf("exit %d, %d starts", out.code, api.starts.Load())
	}
	if !strings.Contains(out.stderr, "The request was denied") || !strings.Contains(out.stderr, "Not before the release") {
		t.Errorf("stderr:\n%s", out.stderr)
	}
}

func TestElevateWaitsForTheApproval(t *testing.T) {
	fastPolling(t)
	api := fakeAPI{
		"POST /api/v1/access-requests":   `{"id":"e1","kind":"token_elevation","status":"pending","pending":true,"url":"http://pt.test/access?request=e1"}`,
		"GET /api/v1/access-requests/e1": `{"id":"e1","kind":"token_elevation","status":"approved","pending":false,"granted_until":"2026-12-01T22:00:00Z"}`,
	}

	out := execute(t, api, "test-token", "elevate", "--for", "15", "--reason", "hotfix")

	if out.code != fault.ExitOK || !strings.Contains(out.stdout, "Elevated") {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", out.code, out.stdout, out.stderr)
	}
}
