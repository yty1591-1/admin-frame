package configspec

// Secret material sources accepted by create / rotate / import entry points.
const (
	SecretSourceGenerate  = "generate"
	SecretSourcePlaintext = "plaintext"
	SecretSourceFile      = "file"
	SecretSourceRef       = "ref" // KMS/HSM handle or opaque external reference
)

// Secret missing policies for bootstrap / startup reconciliation.
const (
	SecretMissingGenerate    = "generate"    // create real local material
	SecretMissingPlaceholder = "placeholder" // create non-deliverable bootstrap material
	SecretMissingRequire     = "require"     // missing blocks startup
	SecretMissingSkip        = "skip"        // leave missing for later provision
)

// LocalRandomRule declares a locally generated random secret.
func LocalRandomRule(minLen, maxLen int, encoding string) *SecretRule {
	return &SecretRule{
		MinLen: minLen, MaxLen: maxLen, Encoding: encoding, AutoGenerate: true,
		AllowedSources: []string{SecretSourceGenerate},
		EnvMissing: map[string]string{
			"non-prod":  SecretMissingGenerate,
			"prod-like": SecretMissingGenerate,
		},
	}
}

// LocalPEMRule declares a locally generated PEM private key (rsa-pem / ec-p256-pem).
func LocalPEMRule(algorithm string) *SecretRule {
	return &SecretRule{
		MinLen: 32, Encoding: "raw", AutoGenerate: false, Algorithm: algorithm,
		AllowedSources: []string{SecretSourceGenerate},
		EnvMissing: map[string]string{
			"non-prod":  SecretMissingGenerate,
			"prod-like": SecretMissingGenerate,
		},
	}
}

// ExternalPlaintextRule declares a third-party credential entered as plaintext.
// Missing values are not auto-seeded; ops must provide real material.
func ExternalPlaintextRule(minLen int) *SecretRule {
	return &SecretRule{
		MinLen: minLen, Encoding: "raw", AutoGenerate: false,
		AllowedSources: []string{SecretSourcePlaintext},
		EnvMissing: map[string]string{
			"non-prod":  SecretMissingSkip,
			"prod-like": SecretMissingSkip,
		},
	}
}

// ExternalFileRule declares a third-party credential uploaded as a file (e.g. fcm-sa-json).
func ExternalFileRule(algorithm string, minLen int) *SecretRule {
	return &SecretRule{
		MinLen: minLen, Encoding: "raw", AutoGenerate: false, Algorithm: algorithm,
		AllowedSources: []string{SecretSourceFile},
		EnvMissing: map[string]string{
			"non-prod":  SecretMissingSkip,
			"prod-like": SecretMissingSkip,
		},
	}
}

// ExternalRefRule declares a KMS/HSM handle or other opaque reference string.
// The stored value is the reference itself, never the referenced private material.
func ExternalRefRule() *SecretRule {
	return &SecretRule{
		MinLen: 1, Encoding: "raw", AutoGenerate: false,
		AllowedSources: []string{SecretSourceRef},
		EnvMissing: map[string]string{
			"non-prod":  SecretMissingSkip,
			"prod-like": SecretMissingSkip,
		},
	}
}
