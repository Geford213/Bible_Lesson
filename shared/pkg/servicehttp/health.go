package servicehttp

import (
	"encoding/json"
	"net/http"
)

type healthResponse struct {
	Service string `json:"service"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
}

func LiveHandler(service string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeHealth(w, http.StatusOK, healthResponse{Service: service, Status: "ok"})
	})
}

// ReadyHandler deliberately reports not_ready until required dependencies
// have been wired. Process liveness alone does not mean the service is ready.
func ReadyHandler(service string) http.Handler {
	return ReadinessHandler(service, nil)
}

func ReadinessHandler(service string, check func(r *http.Request) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if check == nil {
			writeHealth(w, http.StatusServiceUnavailable, healthResponse{
				Service: service, Status: "not_ready", Reason: "dependencies_not_configured",
			})
			return
		}
		if err := check(r); err != nil {
			writeHealth(w, http.StatusServiceUnavailable, healthResponse{
				Service: service, Status: "not_ready", Reason: "dependency_check_failed",
			})
			return
		}
		writeHealth(w, http.StatusOK, healthResponse{Service: service, Status: "ready"})
	})
}

func writeHealth(w http.ResponseWriter, status int, body healthResponse) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
