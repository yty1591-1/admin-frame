package configboot

import (
	"encoding/json"
	"testing"
)

func TestWithProcessIdentity(t *testing.T) {
	got := WithProcessIdentity(map[string]json.RawMessage{
		"log.level": JSONString("info"),
		"addr":      JSONString(":8080"),
	}, ProcessIdentity{Service: "admin-api", Channel: "admin", Env: "staging", Addr: ":8081"})
	if string(got["service"]) != `"admin-api"` || string(got["channel"]) != `"admin"` {
		t.Fatalf("identity = %+v", got)
	}
	if string(got["env"]) != `"staging"` {
		t.Fatalf("env = %q, want staging (must be visible to Validate)", got["env"])
	}
	if string(got["auth.expected_channel"]) != `"admin"` {
		t.Fatalf("expected_channel = %q", got["auth.expected_channel"])
	}
	if string(got["addr"]) != `":8081"` || string(got["server.addr"]) != `":8081"` {
		t.Fatalf("addr override = %+v", got)
	}
	if string(got["log.level"]) != `"info"` {
		t.Fatalf("pulled values lost: %+v", got)
	}
}

func TestSetIfEmpty(t *testing.T) {
	values := map[string]json.RawMessage{"auth.mode": JSONString("demo")}
	SetStringIfEmpty(values, "auth.mode", "jwt")
	SetStringIfEmpty(values, "auth.jwt.issuer", "admin-frame")
	if string(values["auth.mode"]) != `"demo"` {
		t.Fatalf("must not override existing: %q", values["auth.mode"])
	}
	if string(values["auth.jwt.issuer"]) != `"admin-frame"` {
		t.Fatalf("must fill empty: %q", values["auth.jwt.issuer"])
	}
}

func TestApplyChannelProcessDefaults(t *testing.T) {
	admin := map[string]json.RawMessage{}
	ApplyChannelProcessDefaults(admin, "prod", "admin")
	if string(admin["iam.mode"]) != `"enforce"` || string(admin["iam.approval.enabled"]) != `true` {
		t.Fatalf("admin iam: %+v", admin)
	}
	if string(admin["iam.cache.driver"]) != `"redis"` || string(admin["auth.mode"]) != `"jwt"` {
		t.Fatalf("admin auth/cache: %+v", admin)
	}

	c := map[string]json.RawMessage{
		"identity.sms.enabled":      JSONBool(false),
		"identity.sms.driver":       JSONString("memory"),
		"identity.sms.daily_budget": json.RawMessage(`0`),
	}
	ApplyChannelProcessDefaults(c, "staging", "c")
	if string(c["identity.sms.enabled"]) != `true` || string(c["identity.sms.driver"]) != `"aliyun"` {
		t.Fatalf("c sms: %+v", c)
	}
	if string(c["identity.sms.daily_budget"]) != `1000` || string(c["identity.sms.template_id"]) != `"bootstrap-placeholder"` {
		t.Fatalf("c sms budget/template: %+v", c)
	}
	if _, ok := c["iam.mode"]; ok {
		t.Fatalf("c must not set iam.mode: %+v", c)
	}
	if string(c["identity.mfa.admin_required"]) != `false` {
		t.Fatalf("c must clear admin_required: %+v", c)
	}

	biz := map[string]json.RawMessage{"identity.mfa.admin_required": JSONBool(true)}
	ApplyChannelProcessDefaults(biz, "prod", "biz")
	if string(biz["identity.mfa.admin_required"]) != `false` {
		t.Fatalf("biz must clear admin_required: %+v", biz)
	}

	// 非 prod-like 也要给 A/B 端补 iam.mode：JWT 不带 roles，模式 off 时
	// 静态守卫按空角色判定，所有需要权限点的接口都会 403。
	local := map[string]json.RawMessage{}
	ApplyChannelProcessDefaults(local, "dev", "admin")
	if string(local["iam.mode"]) != `"enforce"` {
		t.Fatalf("dev admin must enable IAM enforcement: %+v", local)
	}
	// 但只补 iam.mode，prod 才需要的强制项（审批 / redis 缓存 / jwt）不跟着开。
	for _, k := range []string{"iam.approval.enabled", "iam.cache.driver", "auth.mode"} {
		if _, ok := local[k]; ok {
			t.Fatalf("dev admin must not force %s: %+v", k, local)
		}
	}

	// 快照显式给了值就尊重它：本地想测降级路径仍可写成 shadow。
	shadowed := map[string]json.RawMessage{"iam.mode": JSONString("shadow")}
	ApplyChannelProcessDefaults(shadowed, "dev", "admin")
	if string(shadowed["iam.mode"]) != `"shadow"` {
		t.Fatalf("explicit iam.mode must win in dev: %+v", shadowed)
	}

	// c / worker 不承载 A/B 端权限面，保持 off（不写入）。
	cDev := map[string]json.RawMessage{}
	ApplyChannelProcessDefaults(cDev, "dev", "c")
	if _, ok := cDev["iam.mode"]; ok {
		t.Fatalf("c must stay off in dev: %+v", cDev)
	}

	existing := map[string]json.RawMessage{
		"iam.mode":             JSONString("shadow"),
		"iam.approval.enabled": JSONBool(false),
		"iam.cache.driver":     JSONString("memory"),
	}
	ApplyChannelProcessDefaults(existing, "prod", "admin")
	if string(existing["iam.mode"]) != `"enforce"` || string(existing["iam.approval.enabled"]) != `true` || string(existing["iam.cache.driver"]) != `"redis"` {
		t.Fatalf("admin/biz must force IAM prod gates over snapshot defaults: %+v", existing)
	}
}
