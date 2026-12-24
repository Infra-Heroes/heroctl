package cmd

import (
	"strings"
	"testing"
)

func imageCases() []jsonCase {
	const images = projPath + "/images"
	setup := func(_ *testing.T, a *appAPI) {
		a.on("GET "+images, []map[string]any{
			{"tag": "9a21be8", "digest": "sha256:1", "size_bytes": 12 << 20, "created_at": "2026-12-02T10:00:00Z", "used_by": []string{}, "rollback_for": []string{"web"}},
			{"tag": "1f00d42", "digest": "", "size_bytes": 0, "created_at": nil, "used_by": []string{"web"}},
		})
		a.on("DELETE "+images+"/9a21be8", nil)
	}
	return []jsonCase{
		{
			name: "images list", root: imagesCmd, args: []string{"list", "--project", "app"}, setup: setup,
			array: true, items: 2, keys: ks("tag", "digest", "size_bytes", "created_at", "used_by", "rollback_for"),
			fields: map[string]any{"tag": "9a21be8", "digest": "sha256:1", "size_bytes": 12582912.0, "created_at": "2026-12-02T10:00:00Z",
				"used_by": []any{}, "rollback_for": []any{"web"}},
		},
		{
			name: "images delete", root: imagesCmd, args: []string{"delete", "9a21be8", "--project", "app", "--yes"}, setup: setup,
			keys:    ks("tag", "project", "deleted"),
			fields:  map[string]any{"tag": "9a21be8", "project": "app", "deleted": true},
			changes: []string{"DELETE " + images + "/9a21be8"},
		},
	}
}

func TestImagesDelete_RefusesBeforeAsking(t *testing.T) {
	for tag, want := range map[string]string{
		"1f00d42": `image "1f00d42" is in use by web; deploy another image or delete the app first`,
		"nope":    `image "nope" not found in project "app"; see: heroctl images list --project app`,
	} {
		api := imageCases()[1].prepare(t)
		r := api.run(t, imagesCmd, "", "delete", tag, "--project", "app", "--yes")
		if r.err == nil || !strings.Contains(r.err.Error(), want) {
			t.Errorf("%s: %v, want %s", tag, r.err, want)
		}
	}
}

func TestImagesList_Empty(t *testing.T) {
	api := newAppAPI(t)
	api.on("GET "+projPath+"/images", []any{})
	r := api.run(t, imagesCmd, "", "list", "--project", "app")
	if r.err != nil || r.stdout != "No images in project \"app\".\n" {
		t.Errorf("%q %v", r.stdout, r.err)
	}
}
