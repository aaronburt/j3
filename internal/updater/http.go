package updater

import (
	"encoding/json"
	"net/http"
)

// Handler is everything the updater accepts. POST /update reads no body: there
// is nothing a caller can choose.
func (u *Updater) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		reply(w, http.StatusOK, u.Status())
	})
	mux.HandleFunc("POST /update", func(w http.ResponseWriter, r *http.Request) {
		status, started := u.Start()
		if !started {
			reply(w, http.StatusConflict, status)
			return
		}
		reply(w, http.StatusAccepted, status)
	})
	return mux
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
