package graphql

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// Handler serves queries and mutations over HTTP as JSON POST requests.
func Handler(schema *Schema) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, NewRequestErrorResponse(NewClientError("request must be a POST")))
			return
		}

		var req Request
		if r.Body == nil {
			r.Body = http.NoBody
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			if err == io.EOF {
				err = errors.New("request must include a query")
			}
			writeJSON(w, http.StatusBadRequest, NewRequestErrorResponse(NewClientError("%s", err)))
			return
		}

		op, err := schema.Prepare(req)
		if err == nil && op.Kind == "subscription" {
			err = NewClientError("subscriptions are served over a websocket, not HTTP")
		}
		if err != nil {
			writeJSON(w, http.StatusOK, NewRequestErrorResponse(err))
			return
		}

		data, err := op.Execute(r.Context())
		writeJSON(w, http.StatusOK, NewResponse(data, err))
	})
}

func writeJSON(w http.ResponseWriter, status int, response *Response) {
	body, err := json.Marshal(response)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(body)
}
