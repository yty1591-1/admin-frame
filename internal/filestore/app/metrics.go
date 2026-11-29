package app

// MetricsReporter 是用例层对可观测性的窄接口（FS-R03）。
//
// 由 observability.Metrics 实现；nil 安全——未装配时调用方一律
// 经 report* 助手转发，禁止业务路径直接依赖 prometheus。
// 标签不得含 tenant_id / file_id / filename / URL。
type MetricsReporter interface {
	Upload(result, category string)
	UploadBytes(category string, bytes int64)
	Presign(op, result string)
	Multipart(result, category string)
	Download(result string)
	QuotaRejected()
}

func reportUpload(m MetricsReporter, result, category string) {
	if m != nil {
		m.Upload(result, category)
	}
}

func reportUploadBytes(m MetricsReporter, category string, bytes int64) {
	if m != nil {
		m.UploadBytes(category, bytes)
	}
}

func reportPresign(m MetricsReporter, op, result string) {
	if m != nil {
		m.Presign(op, result)
	}
}

func reportMultipart(m MetricsReporter, result, category string) {
	if m != nil {
		m.Multipart(result, category)
	}
}

func reportDownload(m MetricsReporter, result string) {
	if m != nil {
		m.Download(result)
	}
}

func reportQuotaRejected(m MetricsReporter) {
	if m != nil {
		m.QuotaRejected()
	}
}
