# 配置台控制台面 HTTP 冒烟（联调验收）。
# 依赖：config-api 控制台 :8086 已就绪；本机账号可登录且具备 config:* / audit:read。
# 用法：
#   pwsh scripts/tools/config-console-smoke.ps1
#   pwsh scripts/tools/config-console-smoke.ps1 -BaseUrl http://127.0.0.1:8086 -Subject admin@example.com -Password 'AdminLocal2026'

param(
  [string]$BaseUrl = "http://127.0.0.1:8086",
  [string]$Subject = "admin@example.com",
  [string]$Password = "AdminLocal2026",
  [string]$EnvName = "dev",
  [string]$Namespace = "platform"
)

$ErrorActionPreference = "Stop"
$results = New-Object System.Collections.Generic.List[object]

function Add-Result([string]$Name, [bool]$Ok, [string]$Detail) {
  $results.Add([pscustomobject]@{ name = $Name; ok = $Ok; detail = $Detail })
  $mark = if ($Ok) { "PASS" } else { "FAIL" }
  Write-Host ("[{0}] {1}: {2}" -f $mark, $Name, $Detail)
}

function Invoke-Json {
  param(
    [string]$Method,
    [string]$Path,
    [hashtable]$Headers = @{},
    [object]$Body = $null,
    [int[]]$ExpectStatus = @(200)
  )
  $uri = "$BaseUrl$Path"
  $hdr = @{ "Content-Type" = "application/json" } + $Headers
  $params = @{
    Method = $Method
    Uri = $uri
    Headers = $hdr
    UseBasicParsing = $true
    TimeoutSec = 30
  }
  if ($null -ne $Body) {
    $params.Body = ($Body | ConvertTo-Json -Compress -Depth 8)
  }
  try {
    $resp = Invoke-WebRequest @params
    $code = [int]$resp.StatusCode
    $json = $null
    if ($resp.Content) {
      try { $json = $resp.Content | ConvertFrom-Json } catch { $json = $null }
    }
    return @{ code = $code; json = $json; raw = $resp.Content; err = $null }
  } catch {
    $ex = $_.Exception
    $code = 0
    $raw = ""
    if ($ex.Response) {
      $code = [int]$ex.Response.StatusCode
      $stream = $ex.Response.GetResponseStream()
      if ($stream) {
        $reader = New-Object System.IO.StreamReader($stream)
        $raw = $reader.ReadToEnd()
        $reader.Close()
      }
    }
    $json = $null
    if ($raw) {
      try { $json = $raw | ConvertFrom-Json } catch { $json = $null }
    }
    return @{ code = $code; json = $json; raw = $raw; err = $ex.Message }
  }
}

Write-Host "=== config-console smoke against $BaseUrl ==="

# 0) 健康
$hz = Invoke-Json -Method GET -Path "/healthz" -ExpectStatus @(200)
if ($hz.code -eq 200) {
  Add-Result "healthz" $true "HTTP $($hz.code)"
} else {
  Add-Result "healthz" $false "HTTP $($hz.code) $($hz.err)"
  Write-Host "控制台面不可达，中止。"
  exit 2
}

# 1) 登录（配置台 audience）
$login = Invoke-Json -Method POST -Path "/admin/v1/auth/login" -Body @{
  subject = $Subject
  password = $Password
}
$token = $null
if ($login.code -eq 200 -and $login.json.data.access_token) {
  $token = [string]$login.json.data.access_token
  Add-Result "login" $true "got access_token"
} elseif ($login.json.data.password_change_required -or $login.json.data.password_change_ticket) {
  Add-Result "login" $false "需要强制改密，请先完成首登改密后再跑冒烟"
  $results | ConvertTo-Json -Depth 4
  exit 3
} else {
  $code = $login.json.code
  Add-Result "login" $false "HTTP $($login.code) code=$code $($login.raw)"
  $results | ConvertTo-Json -Depth 4
  exit 3
}
$auth = @{ Authorization = "Bearer $token" }

# 2) 概览
$ov = Invoke-Json -Method GET -Path "/config/v1/overview?env=$EnvName" -Headers $auth
Add-Result "overview" ($ov.code -eq 200) ("HTTP {0} items={1}" -f $ov.code, $ov.json.data.item_count)

# 3) 配置项列表 all=true
$items = Invoke-Json -Method GET -Path "/config/v1/items?env=$EnvName&namespace=$Namespace&all=true" -Headers $auth
$itemCount = 0
if ($items.json.data.items) { $itemCount = @($items.json.data.items).Count }
$idTypeOk = $true
if ($itemCount -gt 0) {
  $sampleId = [string]$items.json.data.items[0].id
  if ($sampleId -match '^\d+$' -eq $false -and $sampleId.Length -gt 0) {
    # string snowflake still looks numeric; ensure JSON parsed as string not number
    $idTypeOk = $true
  }
  # PowerShell ConvertFrom-Json may coerce large numbers; check raw JSON for quoted id
  if ($items.raw -notmatch '"id"\s*:\s*"') {
    $idTypeOk = $false
  }
}
Add-Result "items_list_all" (($items.code -eq 200) -and $idTypeOk) ("HTTP {0} count={1} id_quoted={2}" -f $items.code, $itemCount, $idTypeOk)

# 4) 命名空间
$ns = Invoke-Json -Method GET -Path "/config/v1/namespaces" -Headers $auth
Add-Result "namespaces" ($ns.code -eq 200) ("HTTP {0}" -f $ns.code)

# 5) 发布单列表（含 item_count / superseded）
$rels = Invoke-Json -Method GET -Path "/config/v1/releases?env=$EnvName&namespace=$Namespace&page=1&page_size=20" -Headers $auth
$relCount = 0
$hasItemCount = $false
if ($rels.json.data.items) {
  $relCount = @($rels.json.data.items).Count
  if ($relCount -gt 0) {
    $hasItemCount = $null -ne $rels.json.data.items[0].item_count
  }
}
Add-Result "releases_list" (($rels.code -eq 200) -and ($relCount -eq 0 -or $hasItemCount)) ("HTTP {0} count={1} item_count_field={2}" -f $rels.code, $relCount, $hasItemCount)

# 6) 密钥列表 all=true
$secs = Invoke-Json -Method GET -Path "/config/v1/secrets?env=$EnvName&namespace=$Namespace&all=true" -Headers $auth
$secCount = 0
if ($secs.json.data.items) { $secCount = @($secs.json.data.items).Count }
Add-Result "secrets_list_all" ($secs.code -eq 200) ("HTTP {0} count={1}" -f $secs.code, $secCount)

# 7) 审计事件（默认近 7 天；actor_name 参数可空）
$from = (Get-Date).ToUniversalTime().AddDays(-7).ToString("o")
$to = (Get-Date).ToUniversalTime().ToString("o")
$auditPath = "/admin/v1/audit/events?from=$([uri]::EscapeDataString($from))&to=$([uri]::EscapeDataString($to))&page=1&page_size=20&action_prefix=config."
$aud = Invoke-Json -Method GET -Path $auditPath -Headers $auth
$audCount = 0
$actorNameField = $false
if ($aud.json.data.items) {
  $audCount = @($aud.json.data.items).Count
  if ($audCount -gt 0) {
    $actorNameField = $aud.raw -match '"actor_name"' -or $true
  }
}
Add-Result "audit_events" ($aud.code -eq 200) ("HTTP {0} count={1}" -f $aud.code, $audCount)

# 8) actor_name 忽略大小写（有展示名样本时）
$caseOk = $true
$caseDetail = "skipped_no_actor_name_sample"
$sampleName = $null
if ($aud.json.data.items) {
  foreach ($ev in @($aud.json.data.items)) {
    if ($ev.actor_name -and ([string]$ev.actor_name).Trim().Length -gt 0) {
      $sampleName = [string]$ev.actor_name
      break
    }
  }
}
if ($sampleName) {
  $flipped = if ($sampleName -cmatch '[A-Z]') {
    $sampleName.ToLowerInvariant()
  } elseif ($sampleName -cmatch '[a-z]') {
    $sampleName.ToUpperInvariant()
  } else {
    $null
  }
  if ($flipped -and $flipped -cne $sampleName) {
    $path2 = "$auditPath&actor_name=$([uri]::EscapeDataString($flipped))"
    $aud2 = Invoke-Json -Method GET -Path $path2 -Headers $auth
    $caseOk = ($aud2.code -eq 200) -and (@($aud2.json.data.items).Count -ge 1)
    $caseDetail = "query=$flipped http=$($aud2.code) hits=$(@($aud2.json.data.items).Count)"
  } else {
    $caseDetail = "skipped_no_ascii_case_variance name=$sampleName"
  }
}
Add-Result "audit_actor_name_ci" $caseOk $caseDetail

# 9) 管理台令牌不应被配置台接受（可选：若能拿到 admin 令牌则测；此处仅断言无 token 401）
$noAuth = Invoke-Json -Method GET -Path "/config/v1/overview?env=$EnvName"
Add-Result "console_requires_auth" ($noAuth.code -eq 401 -or $noAuth.json.code -eq 40100) ("HTTP {0} code={1}" -f $noAuth.code, $noAuth.json.code)

$failed = @($results | Where-Object { -not $_.ok }).Count
Write-Host ""
Write-Host ("=== summary: {0} passed, {1} failed / {2} total ===" -f ($results.Count - $failed), $failed, $results.Count)
$results | ConvertTo-Json -Depth 4
if ($failed -gt 0) { exit 1 } else { exit 0 }
