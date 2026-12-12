package assistantwire

// The model_led enablement bundle was retired with the model_led tier. Its routes stay registered for one release so
// older clients get a definite answer: GET is 404 model_led_retired (every client already treats a 404 as "this hub
// has no bundle" and writes the policy alone) and POST is 410 model_led_retired, changing nothing.
const (
	RouteModelLedBundlePreview = "GET /api/v1/assistant/settings/model-led-bundle"
	RouteModelLedBundleApply   = "POST /api/v1/assistant/settings/model-led-bundle"
)

func init() { Routes = append(Routes, RouteModelLedBundlePreview, RouteModelLedBundleApply) }
