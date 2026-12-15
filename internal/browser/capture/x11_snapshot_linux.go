//go:build linux

package capture

import (
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

type x11Snapshot struct {
	window, parent, root, owner xproto.Window
	visual                      xproto.Visualid
	depth                       byte
	border                      uint16
	geometry                    Geometry
}

// CEF child windows can inherit ownership from a shell carrying _NET_WM_PID.
// Only the supplied child is a capture target, even when the PID is inherited.
func snapshotX11(c *xgb.Conn, target xproto.Window, pid uint32) (x11Snapshot, *Error) {
	atom, err := xproto.InternAtom(c, true, 11, "_NET_WM_PID").Reply()
	if err != nil || atom == nil || atom.Atom == 0 {
		return x11Snapshot{}, x11Error("target_unavailable", "owner_property")
	}
	window := target
	var parent xproto.Window
	for level := 0; level < 32; level++ {
		tree, err := xproto.QueryTree(c, window).Reply()
		if err != nil || tree == nil || window == tree.Root {
			return x11Snapshot{}, x11Error("invalid_target", "window_ancestry")
		}
		if level == 0 {
			parent = tree.Parent
		}
		owner, err := xproto.GetProperty(c, false, window, atom.Atom, xproto.AtomCardinal, 0, 1).Reply()
		if err != nil || owner == nil {
			return x11Snapshot{}, x11Error("target_unavailable", "owner_readback")
		}
		if owner.Type != 0 {
			if owner.Format != 32 || owner.Type != xproto.AtomCardinal || owner.BytesAfter != 0 || len(owner.Value) != 4 || xgb.Get32(owner.Value) != pid {
				return x11Snapshot{}, x11Error("invalid_target", "owner_mismatch")
			}
			attrs, err := xproto.GetWindowAttributes(c, target).Reply()
			if err != nil || attrs == nil || attrs.MapState != xproto.MapStateViewable || attrs.Class != xproto.WindowClassInputOutput {
				return x11Snapshot{}, x11Error("target_unavailable", "window_not_viewable")
			}
			bounds, err := xproto.GetGeometry(c, xproto.Drawable(target)).Reply()
			if err != nil || bounds == nil || bounds.Width == 0 || bounds.Height == 0 || bounds.Width > 8192 || bounds.Height > 8192 || int64(bounds.Width)*int64(bounds.Height) > maxPixels {
				return x11Snapshot{}, x11Error("target_unavailable", "window_bounds")
			}
			pos, err := xproto.TranslateCoordinates(c, target, tree.Root, 0, 0).Reply()
			if err != nil || pos == nil || !pos.SameScreen {
				return x11Snapshot{}, x11Error("target_unavailable", "window_position")
			}
			b := Bounds{X: int(pos.DstX), Y: int(pos.DstY), Width: int(bounds.Width), Height: int(bounds.Height)}
			return x11Snapshot{window: target, parent: parent, root: tree.Root, owner: window, visual: attrs.Visual, depth: bounds.Depth, border: bounds.BorderWidth, geometry: Geometry{
				ChildClientScreen: b, FrameScreen: b, Crop: Bounds{Width: b.Width, Height: b.Height}, FrameBoundsKind: "x11_application_window_client_pixels",
			}}, nil
		}
		if tree.Parent == 0 || tree.Parent == window {
			break
		}
		window = tree.Parent
	}
	return x11Snapshot{}, x11Error("invalid_target", "owner_not_found")
}

func formatX11(setup *xproto.SetupInfo, snapshot x11Snapshot) (x11Pixels, *Error) {
	f := x11Pixels{width: snapshot.geometry.Crop.Width, height: snapshot.geometry.Crop.Height, msb: setup.ImageByteOrder == xproto.ImageOrderMSBFirst}
	for _, format := range setup.PixmapFormats {
		if format.Depth == snapshot.depth {
			f.bpp = int(format.BitsPerPixel)
			f.pad = int(format.ScanlinePad)
			break
		}
	}
	for _, screen := range setup.Roots {
		if screen.Root != snapshot.root {
			continue
		}
		for _, depth := range screen.AllowedDepths {
			if depth.Depth != snapshot.depth {
				continue
			}
			for _, visual := range depth.Visuals {
				if visual.VisualId != snapshot.visual {
					continue
				}
				if visual.Class != xproto.VisualClassTrueColor {
					return f, x11Error("capture_unavailable", "visual_not_truecolor")
				}
				f.red, f.green, f.blue = visual.RedMask, visual.GreenMask, visual.BlueMask
				return f, nil
			}
		}
	}
	return f, x11Error("capture_unavailable", "visual_format")
}

func x11Error(code, stage string) *Error { return &Error{Code: code, Stage: stage} }
