package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestMemoryTopicsAPI(t *testing.T) {
	ts := newServer(t, &fakeLLM{})
	client := loginClient(t, ts)
	base := ts.URL + "/api/memory/topics"
	call := func(method, url, body string, want int, out any) {
		t.Helper()
		resp := sendJSON(t, client, method, url, body)
		defer resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("%s %s: %d, want %d", method, url, resp.StatusCode, want)
		}
		if out != nil {
			if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
	}
	var list []topicJSON
	call("GET", base, "", http.StatusOK, &list)
	if list == nil || len(list) != 0 {
		t.Fatalf("empty list: %+v", list)
	}
	call("PUT", base+"/home-lab", `{"description":"Home servers","content":"NAS runs ZFS"}`, http.StatusNoContent, nil)
	call("PUT", base+"/home-lab", `{"content":"no description"}`, http.StatusBadRequest, nil)
	call("PUT", base+"/Bad", `{"description":"d","content":"x"}`, http.StatusBadRequest, nil)
	call("PUT", base+"/big", `{"description":"d","content":"`+strings.Repeat("x", 8193)+`"}`, http.StatusBadRequest, nil)
	call("GET", base, "", http.StatusOK, &list)
	if len(list) != 1 || list[0].Name != "home-lab" || list[0].Description != "Home servers" || list[0].Size != 12 || list[0].Content != nil {
		t.Fatalf("list: %+v", list)
	}
	var one topicJSON
	call("GET", base+"/home-lab", "", http.StatusOK, &one)
	if one.Content == nil || *one.Content != "NAS runs ZFS" {
		t.Fatalf("topic: %+v", one)
	}
	call("DELETE", base+"/home-lab", "", http.StatusNoContent, nil)
	call("GET", base+"/home-lab", "", http.StatusNotFound, nil)
	call("DELETE", base+"/home-lab", "", http.StatusNotFound, nil)
}
