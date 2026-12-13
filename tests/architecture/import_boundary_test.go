package architecture_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

var forbiddenCoreImportPrefixes = []string{
	"github.com/gofiber/",
	"gorm.io/",
	"github.com/redis/",
	"github.com/go-sql-driver/",
}

func isForbiddenCoreImport(importPath string) bool {
	for _, prefix := range forbiddenCoreImportPrefixes {
		if strings.HasPrefix(importPath, prefix) {
			return true
		}
	}
	return false
}

func TestCorePackagesDoNotImportInfrastructure(t *testing.T) {
	// Self-check that the guardrail catches forbidden imports even before internal/domain is populated.
	require.True(t, isForbiddenCoreImport("github.com/gofiber/fiber/v3"))
	require.True(t, isForbiddenCoreImport("gorm.io/gorm"))
	require.True(t, isForbiddenCoreImport("github.com/redis/go-redis/v9"))
	require.True(t, isForbiddenCoreImport("github.com/go-sql-driver/mysql"))
	require.False(t, isForbiddenCoreImport("context"))

	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)

	fset := token.NewFileSet()
	for _, relDir := range []string{filepath.Join("internal", "domain"), filepath.Join("internal", "application")} {
		dir := filepath.Join(repoRoot, relDir)
		if _, statErr := os.Stat(dir); os.IsNotExist(statErr) {
			continue
		}
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() || !strings.HasSuffix(d.Name(), ".go") {
				return nil
			}
			file, parseErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if parseErr != nil {
				return parseErr
			}
			for _, imp := range file.Imports {
				impPath := strings.Trim(imp.Path.Value, `"`)
				if isForbiddenCoreImport(impPath) {
					t.Errorf("forbidden infrastructure import %q in core file %s", impPath, path)
				}
			}
			return nil
		})
		require.NoError(t, err)
	}
}
