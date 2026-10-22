package shell

// Bounds is the initial CEF Views rectangle in device-independent pixels.
type Bounds struct {
	X, Y, Width, Height int32
}

// Options is read once while the CEF-owned window starts.
type Options struct {
	Title            string
	ArtifactsHost    string
	ArtifactsFolder  string
	ObjectsFolder    string
	BrowserCachePath string
	BrowserLogPath   string
	WindowStatePath  string
	Bounds           Bounds
}

const (
	defaultWidth  = 1024
	defaultHeight = 768
)

func (o Options) bounds() Bounds {
	b := o.Bounds
	if b.Width <= 0 {
		b.Width = defaultWidth
	}
	if b.Height <= 0 {
		b.Height = defaultHeight
	}
	return b
}
