package craze

import (
	"io/fs"
	"path/filepath"
	"testing"
)

func TestCrazeSkillFSContainsBundledSkill(t *testing.T) {
	for _, rel := range []string{"skills/craze/SKILL.md", "skills/craze/references/commands.md"} {
		data, err := fs.ReadFile(CrazeSkillFS, rel)
		if err != nil {
			t.Fatalf("missing embedded %s: %v", rel, err)
		}
		if len(data) == 0 {
			t.Fatalf("embedded %s is empty", rel)
		}
	}
	err := fs.WalkDir(CrazeSkillFS, "skills/craze", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && filepath.Ext(path) == ".go" {
			t.Errorf("unexpected Go source file inside embedded skill tree: %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
