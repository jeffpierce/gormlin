package config

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPagePermissionEditSetsReplacesAndClears(t *testing.T) {
	c, err := applyPagePermission(Config{}, seam.PagePermissionEdit{Origin: "https://Example.com/", Permission: "camera", Decision: "allow"})
	if err != nil || len(c.PagePermissions) != 1 || c.PagePermissions[0].Origin != "https://example.com" {
		t.Fatalf("set: %+v %v", c.PagePermissions, err)
	}
	c, err = applyPagePermission(c, seam.PagePermissionEdit{Origin: "https://Example.com", Permission: "camera", Decision: "block"})
	if err != nil || len(c.PagePermissions) != 1 || PagePermissionDecision(c.PagePermissions, "https://example.com", "camera") != "block" {
		t.Fatalf("replace: %+v %v", c.PagePermissions, err)
	}
	c, err = applyPagePermission(c, seam.PagePermissionEdit{Origin: "https://Example.com", Permission: "camera"})
	if err != nil || len(c.PagePermissions) != 0 {
		t.Fatalf("clear: %+v %v", c.PagePermissions, err)
	}
}

func TestPagePermissionEditRefusesBadShapes(t *testing.T) {
	for _, edit := range []seam.PagePermissionEdit{
		{Origin: "example.com", Permission: "camera", Decision: "allow"},
		{Origin: "https://example.com/path", Permission: "camera", Decision: "allow"},
		{Origin: "https://example.com", Permission: "Camera!", Decision: "allow"},
		{Origin: "https://example.com", Permission: "camera", Decision: "maybe"},
	} {
		if _, err := applyPagePermission(Config{}, edit); err == nil {
			t.Fatalf("edit %+v was accepted", edit)
		}
	}
}
