package server

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestTimeZoneAPI(t *testing.T) {
	ts, client, _, _ := newCronServer(t)
	zone := func(method, body string, want int) timeZoneJSON {
		t.Helper()
		code, raw := doJSON(t, client, method, ts.URL+"/api/timezone", body)
		if code != want {
			t.Fatalf("%s %s: %d %s", method, body, code, raw)
		}
		var z timeZoneJSON
		json.Unmarshal(raw, &z)
		return z
	}
	schedule := func(method, path, body string, want int) string {
		t.Helper()
		code, raw := doJSON(t, client, method, ts.URL+path, body)
		if code != want {
			t.Fatalf("%s %s: %d %s", method, path, code, raw)
		}
		var out struct {
			ID       string `json:"id"`
			Schedule string `json:"schedule"`
		}
		json.Unmarshal(raw, &out)
		return out.Schedule + "|" + out.ID
	}

	if z := zone("GET", "", http.StatusOK); z != (timeZoneJSON{}) {
		t.Fatalf("%+v", z)
	}
	zone("PUT", `{"detected":"Nowhere/Else"}`, http.StatusBadRequest)
	zone("PUT", `{"detected":""}`, http.StatusBadRequest)
	zone("PUT", `{"choice":"Local"}`, http.StatusBadRequest)
	zone("PUT", `{"detected":"Europe/London"}`, http.StatusOK)
	if z := zone("PUT", `{"choice":"Asia/Tokyo"}`, http.StatusOK); z.Zone != "Asia/Tokyo" || z.Detected != "Europe/London" {
		t.Fatalf("%+v", z)
	}
	if z := zone("PUT", `{"choice":""}`, http.StatusOK); z.Zone != "Europe/London" {
		t.Fatalf("%+v", z)
	}

	created := schedule("POST", "/api/crons", `{"name":"n","schedule":"0 9 * * *","prompt":"p"}`, http.StatusCreated)
	want := "CRON_TZ=Europe/London 0 9 * * *"
	got, id := created[:len(want)], created[len(want)+1:]
	if got != want {
		t.Fatalf("created %q", created)
	}
	schedule("POST", "/api/crons", `{"name":"n","schedule":"CRON_TZ=UTC","prompt":"p"}`, http.StatusBadRequest)

	// Editing something else after the zone changes leaves the schedule alone.
	zone("PUT", `{"choice":"Asia/Tokyo"}`, http.StatusOK)
	if got := schedule("PUT", "/api/crons/"+id, `{"name":"renamed","schedule":"`+want+`","prompt":"p"}`, http.StatusOK); got != want+"|"+id {
		t.Fatalf("unchanged %q", got)
	}
	if got := schedule("PUT", "/api/crons/"+id, `{"name":"n","schedule":"0 10 * * *","prompt":"p"}`, http.StatusOK); got != "CRON_TZ=Asia/Tokyo 0 10 * * *|"+id {
		t.Fatalf("changed %q", got)
	}
}
