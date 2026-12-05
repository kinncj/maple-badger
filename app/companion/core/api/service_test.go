package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kinncj/maple-badger/app/companion/core/requests"
)

type fakeService struct{ st ServiceState }

func (f *fakeService) State() (ServiceState, error) { return f.st, nil }
func (f *fakeService) SetEnabled(on bool) (ServiceState, error) {
	f.st.Enabled = on
	return f.st, nil
}

func serviceCall(t *testing.T, h http.Handler, method, body string) (int, ServiceState) {
	t.Helper()
	req := httptest.NewRequest(method, "/v1/service", bytes.NewBufferString(body))
	req.Host = "127.0.0.1:7341"
	req.Header.Set("Authorization", "Bearer secret-token")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var st ServiceState
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	return rec.Code, st
}

func TestServiceSwitch(t *testing.T) {
	fake := &fakeService{st: ServiceState{Supported: true, Path: "/x"}}
	h := (&Server{Store: requests.NewStore(nil), Token: "secret-token", Setup: Setup{Service: fake}}).Handler()

	if code, st := serviceCall(t, h, http.MethodGet, ""); code != 200 || !st.Supported || st.Enabled {
		t.Fatalf("get: %d %+v", code, st)
	}
	if code, st := serviceCall(t, h, http.MethodPut, `{"enabled":true}`); code != 200 || !st.Enabled {
		t.Fatalf("enable: %d %+v", code, st)
	}
	if code, _ := serviceCall(t, h, http.MethodPut, `{}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("missing enabled: %d", code)
	}
	if code, _ := serviceCall(t, h, http.MethodPut, `{"enabled":true,"x":1}`); code != http.StatusBadRequest {
		t.Fatalf("unknown field: %d", code)
	}

	none := (&Server{Store: requests.NewStore(nil), Token: "secret-token"}).Handler()
	if code, st := serviceCall(t, none, http.MethodGet, ""); code != 200 || st.Supported {
		t.Fatalf("unsupported get: %d %+v", code, st)
	}
	if code, _ := serviceCall(t, none, http.MethodPut, `{"enabled":true}`); code != http.StatusNotImplemented {
		t.Fatalf("unsupported put: %d", code)
	}
}

func TestServiceIsNotOnTheRemoteAPI(t *testing.T) {
	h := (&Server{Store: requests.NewStore(nil), Token: "secret-token", Setup: Setup{Service: &fakeService{}}}).RemoteHandler()
	if code, _ := serviceCall(t, h, http.MethodPut, `{"enabled":true}`); code != http.StatusNotFound && code != http.StatusMethodNotAllowed {
		t.Fatalf("remote put /v1/service: %d", code)
	}
}
