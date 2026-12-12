// Package machineresources serves GET /api/v1/assistant/machine-resources: each listed computer's resource summary and
// where the hub would place new work. The snapshots and the recommendations are the assistant's, behind Host; the
// package decides only which roles read no space session.
//
//persona:layer application
package machineresources

import (
	"context"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The roles the hub names on a relayed request (assistantwire.RoleHeader) whose answer leaves out space sessions.
const (
	roleExtension = "extension"
	roleScoped    = "scoped"
)

// Host is what the route needs from the assistant, as wire values only.
type Host interface {
	// MachineResources reads every listed computer's resource summary and the placement recommendations, without
	// space sessions when excludeSpaces is set. complete says the device list was complete; excluded counts the
	// computers it names that belong to another manager.
	MachineResources(ctx context.Context, excludeSpaces bool) ([]assistantwire.MachineResourceSummary, []assistantwire.MachinePlacementRecommendation, bool, int, error)
}

// RegisterRoutes serves GET /api/v1/assistant/machine-resources under machines.read.
// It shares the snapshot builder with the machines_list tool while omitting connection errors, session details,
// launcher error text, and (for extension and scoped tokens) every space session from working_agents.
func RegisterRoutes(handle func(string, http.HandlerFunc), host Host) {
	handle("GET /api/v1/assistant/machine-resources", func(w http.ResponseWriter, r *http.Request) {
		role := r.Header.Get(assistantwire.RoleHeader)
		excludeSpaces := role == roleExtension || role == roleScoped
		machines, recommendations, complete, excluded, err := host.MachineResources(r.Context(), excludeSpaces)
		if err != nil {
			apierr.Write(w, http.StatusServiceUnavailable, err)
			return
		}
		// Clients read both lists as arrays: a host's nil list still answers [], never null.
		if machines == nil {
			machines = []assistantwire.MachineResourceSummary{}
		}
		if recommendations == nil {
			recommendations = []assistantwire.MachinePlacementRecommendation{}
		}
		apierr.WriteJSON(w, map[string]any{
			"machines":        machines,
			"recommendations": recommendations,
			"complete":        complete,
			"excluded_count":  excluded,
		})
	})
}
