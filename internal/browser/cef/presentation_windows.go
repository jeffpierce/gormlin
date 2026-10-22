//go:build windows

package cef

func (h *Host) ApplyPresentation(handle Handle, rect Rect, holes []OcclusionRect, _ float64, visible bool) (error, error) {
	if err := h.SetBounds(handle, rect); err != nil {
		return err, nil
	}
	err := h.SetWindowOcclusions(handle, holes)
	return h.Show(handle, visible && err == nil), err
}
