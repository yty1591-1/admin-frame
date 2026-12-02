package app_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/admin-frame/admin-frame/internal/configcenter/app"
	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
)

// TestComposeInstallFixturesPassEnvValidation 守护 deploy/compose/install 模板
// 能通过对应环境的导入校验（拒绝项必须为空）。
func TestComposeInstallFixturesPassEnvValidation(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", ".."))
	cases := []struct {
		file string
		env  string
	}{
		{"deploy/compose/install/local.yaml", domain.EnvLocal},
		{"deploy/compose/install/dev.yaml", domain.EnvDev},
		{"deploy/compose/install/test.yaml", domain.EnvTest},
		{"deploy/compose/install/staging.yaml", domain.EnvStaging},
		{"deploy/compose/install/prod.yaml", domain.EnvProd},
		{"deploy/compose/install/prod-rehearsal.yaml", domain.EnvProd},
	}
	actor := app.Actor{SubjectID: "system:setup-token", ActorType: "system", Channel: "admin"}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(root, tc.file)) // #nosec G304 -- 读取仓库内固定 fixture 路径，非请求输入。
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			install := newImportService(t, tc.env)
			result, err := install.Import(context.Background(), app.ImportInput{
				Env: tc.env, Actor: actor, Content: raw,
			})
			if err != nil {
				t.Fatalf("Import: %v", err)
			}
			if result.RejectedCount != 0 {
				t.Fatalf("rejected=%+v", result.Rejected)
			}
			if result.AcceptedCount == 0 {
				t.Fatal("expected accepted keys")
			}
		})
	}
}
