package health

import (
	"context"
	"encoding/json"
	"net/http"
)

// Pinger defines the minimal interface for checking database connectivity.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Handler returns an HTTP handler that checks application and database health.
func Handler(p Pinger) http.HandlerFunc {
	return HandlerWithStorage(p, nil)
}

// HandlerWithStorage checks both database and object storage connectivity when provided.
func HandlerWithStorage(dbPinger Pinger, storagePinger Pinger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		resp := map[string]string{
			"status": "ok",
		}

		if err := dbPinger.Ping(ctx); err != nil {
			resp["status"] = "unhealthy"
			resp["database"] = "unhealthy"
			if storagePinger != nil {
				resp["storage"] = "unknown"
			}
			writeJSON(w, http.StatusServiceUnavailable, resp)
			return
		}
		resp["database"] = "healthy"

		if storagePinger != nil {
			if err := storagePinger.Ping(ctx); err != nil {
				resp["status"] = "unhealthy"
				resp["storage"] = "unhealthy"
				writeJSON(w, http.StatusServiceUnavailable, resp)
				return
			}
			resp["storage"] = "healthy"
		}

		writeJSON(w, http.StatusOK, resp)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
