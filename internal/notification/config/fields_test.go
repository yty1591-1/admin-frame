package config_test

import (
	"testing"

	notificationconfig "github.com/admin-frame/admin-frame/internal/notification/config"
	"github.com/admin-frame/admin-frame/pkg/configspec"
)

func TestFieldSpecsCoverNotificationKeys(t *testing.T) {
	fields := notificationconfig.FieldSpecs()
	byKey := map[string]configspec.Field{}
	for _, field := range fields {
		if field.Namespace != "notification" {
			t.Fatalf("field %q namespace=%q, want notification", field.Key, field.Namespace)
		}
		if field.Owner != "team-notification" {
			t.Fatalf("field %q owner=%q", field.Key, field.Owner)
		}
		if _, dup := byKey[field.Key]; dup {
			t.Fatalf("duplicate notification field %q", field.Key)
		}
		byKey[field.Key] = field
	}

	required := []string{
		"notification.blacklist_salt", "notification.callback_secret",
		"notification.smtp.password", "notification.sms.aliyun.access_key_id",
		"notification.sms.aliyun.access_key_secret", "notification.push.apns.private_key",
		"notification.push.fcm.credentials_json",
		"notification.channels.email.driver", "notification.channels.email.from",
		"notification.channels.email.from_name", "notification.channels.email.smtp.host",
		"notification.channels.email.smtp.port", "notification.channels.email.smtp.encryption",
		"notification.channels.email.smtp.auth", "notification.channels.email.smtp.username",
		"notification.channels.email.smtp.helo_name",
		"notification.channels.email.smtp.tls_min_version",
		"notification.channels.email.smtp.allow_insecure",
		"notification.channels.sms.driver", "notification.channels.sms.template_id",
		"notification.channels.sms.sign_name",
		"notification.channels.push.driver", "notification.channels.push.platform",
	}
	if len(byKey) != len(required) {
		t.Fatalf("field count=%d, want %d", len(byKey), len(required))
	}
	for _, key := range required {
		if _, ok := byKey[key]; !ok {
			t.Fatalf("missing notification field %q", key)
		}
	}

	emailDriver := byKey["notification.channels.email.driver"]
	if string(emailDriver.EnvDefaults["prod-like"]) != `"disabled"` || string(emailDriver.EnvDefaults["non-prod"]) != `"memory"` {
		t.Fatalf("email.driver env defaults=%v", emailDriver.EnvDefaults)
	}
	if !byKey["notification.blacklist_salt"].Sensitive || byKey["notification.blacklist_salt"].SecretRule == nil {
		t.Fatal("blacklist_salt must be sensitive with SecretRule")
	}
	apns := byKey["notification.push.apns.private_key"].SecretRule
	if apns == nil || len(apns.AllowedSources) != 1 || apns.AllowedSources[0] != configspec.SecretSourcePlaintext {
		t.Fatalf("apns must be external plaintext rule, got %+v", apns)
	}
	fcm := byKey["notification.push.fcm.credentials_json"].SecretRule
	if fcm == nil || fcm.Algorithm != "fcm-sa-json" || fcm.EnvMissing["prod-like"] != configspec.SecretMissingSkip {
		t.Fatalf("fcm must skip missing placeholders, got %+v", fcm)
	}
	from := byKey["notification.channels.email.from"]
	if len(from.Default) != 0 || from.NoDefaultReason == "" {
		t.Fatalf("email.from must declare no shared default, got %+v", from)
	}
}
