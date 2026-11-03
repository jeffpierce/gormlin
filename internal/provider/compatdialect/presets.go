package compatdialect

// Preset is data, not code: it prefills the registration form. No adapter or
// host code branches on a preset name; it branches on the stored dialect.
type Preset struct {
	Kind        string
	Label       string
	BaseURL     string
	PriceSource string
	Dialect     Dialect
}

const (
	KindOpenRouter = "openrouter"
	KindFireworks  = "fireworks"
	KindCustom     = "custom"
)

const (
	PriceListing  = "listing"
	PriceOperator = "operator"
	PriceUnpriced = "unpriced"
)

// Presets returns the three first hosts. Only facts read on the vendor docs
// are declared; everything else stays unknown until the operator probes.
func Presets() []Preset {
	return []Preset{
		{Kind: KindOpenRouter, Label: "OpenRouter", BaseURL: "https://openrouter.ai/api/v1", PriceSource: PriceListing,
			Dialect: Dialect{ModelListing: Declare(Supported), ReasoningField: Declare(Reasoning), RequireParameters: Declare(True)}.Normalize()},
		// Fireworks docs describe no OpenAI-compatible listing, so nothing is declared.
		{Kind: KindFireworks, Label: "Fireworks", BaseURL: "https://api.fireworks.ai/inference/v1", PriceSource: PriceUnpriced,
			Dialect: Dialect{}.Normalize()},
	}
}

func PresetByKind(kind string) (Preset, bool) {
	for _, p := range Presets() {
		if p.Kind == kind {
			return p, true
		}
	}
	return Preset{}, false
}

func ValidKind(kind string) bool {
	if kind == KindCustom {
		return true
	}
	_, ok := PresetByKind(kind)
	return ok
}

func ValidPriceSource(source string) bool {
	return source == PriceListing || source == PriceOperator || source == PriceUnpriced
}

// FormPresets is what the registration form offers: the registered hosts, then
// the custom host with no prefilled URL. The page reads this over the bridge and
// keeps no copy.
func FormPresets() []Preset {
	return append(Presets(), Preset{Kind: KindCustom, Label: "Custom host", PriceSource: PriceUnpriced, Dialect: Dialect{}.Normalize()})
}
