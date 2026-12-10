{{/* 单个 workload 的 Deployment / StatefulSet。*/}}
{{- define "admin-frame.workload" -}}
{{- $root := .root -}}
{{- $key := .key -}}
{{- $w := index $root.Values.workloads $key -}}
{{- if $w.enabled -}}
{{- $stateful := $w.statefulset.enabled | default false -}}
apiVersion: apps/v1
kind: {{ if $stateful }}StatefulSet{{ else }}Deployment{{ end }}
metadata:
  name: {{ include "admin-frame.fullname" $root }}-{{ $key }}
  labels:
    {{- include "admin-frame.labels" (dict "root" $root "component" $key) | nindent 4 }}
spec:
  replicas: {{ $w.replicas }}
  {{- if $stateful }}
  serviceName: {{ include "admin-frame.fullname" $root }}-{{ $key }}-headless
  podManagementPolicy: Parallel
  {{- else }}
  strategy:
    type: RollingUpdate
    rollingUpdate:
      maxUnavailable: 0
      maxSurge: 1
  {{- end }}
  selector:
    matchLabels:
      {{- include "admin-frame.selectorLabels" (dict "root" $root "component" $key) | nindent 6 }}
  template:
    metadata:
      labels:
        {{- include "admin-frame.selectorLabels" (dict "root" $root "component" $key) | nindent 8 }}
        {{- with $root.Values.podLabels }}
        {{- toYaml . | nindent 8 }}
        {{- end }}
      annotations:
        # ConfigMap 内容变化时必须滚动 Pod：K8s 不会因挂载的 ConfigMap 更新而重建 Pod，
        # 否则 helm upgrade 显示 deployed，进程却仍在读旧配置（2026-11-05 OIDC issuer 演练实测）。
        checksum/config: {{ include "admin-frame.appConfig" (dict "root" $root "key" $key) | sha256sum | quote }}
        {{- with $root.Values.podAnnotations }}
        {{- toYaml . | nindent 8 }}
        {{- end }}
    spec:
      serviceAccountName: {{ include "admin-frame.serviceAccountName" $root }}
      {{- with $root.Values.imagePullSecrets }}
      imagePullSecrets:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      securityContext:
        {{- toYaml $root.Values.podSecurityContext | nindent 8 }}
      terminationGracePeriodSeconds: 30
      containers:
        - name: {{ $key }}
          image: {{ include "admin-frame.image" (dict "root" $root "workload" $w) }}
          imagePullPolicy: {{ $root.Values.image.pullPolicy }}
          ports:
            - name: http
              containerPort: {{ $w.port }}
              protocol: TCP
            {{- if and (eq $key "config") $w.consolePort }}
            # 配置台控制台面（浏览器）；内部拉配置仍走 http 端口。
            - name: console
              containerPort: {{ $w.consolePort }}
              protocol: TCP
            {{- end }}
            {{- if and $w.tunnel $w.tunnel.enabled }}
            # 机器人网关 mTLS 隧道端口：只在显式启用时暴露。
            - name: robot-tunnel
              containerPort: {{ $w.tunnel.port | default 9443 }}
              protocol: TCP
            {{- end }}
          securityContext:
            {{- toYaml $root.Values.securityContext | nindent 12 }}
          {{- if $w.probes.enabled }}
          startupProbe:
            httpGet:
              path: /healthz
              port: http
            failureThreshold: 30
            periodSeconds: 2
          livenessProbe:
            httpGet:
              path: /healthz
              port: http
            periodSeconds: 10
            timeoutSeconds: 3
            failureThreshold: 3
          readinessProbe:
            httpGet:
              path: /readyz
              port: http
            periodSeconds: 5
            timeoutSeconds: 3
            failureThreshold: 2
          {{- end }}
          resources:
            {{- toYaml $w.resources | nindent 12 }}
          {{- $ccEnabled := and $root.Values.configCenter.enabled (ne $key "config") }}
          {{- $installTok := and (eq $key "config") $root.Values.configCenter.installSetupToken.secretName }}
          {{- $tunnelTLS := and $w.tunnel $w.tunnel.enabled (($w.tunnel).tls).secretName }}
          {{- $tunnelServer := and $w.tunnel $w.tunnel.enabled }}
          {{- $tunnelChart := (($root.Values.workloads).tunnel) }}
          {{- $tunnelClient := and $w.robotTunnelClient $tunnelChart.enabled }}
          env:
            # POD_NAME / POD_IP 对所有工作负载注入：本身是通用身份信息（日志关联、
            # 排障时确认是哪一份副本）。但只有 tunnel 会用它拼会话位置记录的 pod 名，
            # 也只有 tunnel 与 admin 读取下面的 ROBOT_TUNNEL_AFFINITY 开关——
            # 其他工作负载带这两个变量不代表它们参与亲和路由。
            - name: POD_NAME
              valueFrom:
                fieldRef:
                  fieldPath: metadata.name
            - name: POD_IP
              valueFrom:
                fieldRef:
                  fieldPath: status.podIP
            {{- if or $tunnelServer (eq $key "admin") }}
            - name: ROBOT_TUNNEL_AFFINITY
              value: {{ $root.Values.robotTunnelAffinity.mode | quote }}
            {{- end }}
            {{- if and (eq $key "config") $w.consolePort }}
            - name: CONFIG_API_CONSOLE_ADDR
              value: {{ printf ":%d" (int $w.consolePort) | quote }}
            {{- end }}
            {{- with $root.Values.env }}
            {{- toYaml . | nindent 12 }}
            {{- end }}
            {{- if $root.Values.identitySecrets.enabled }}
            - name: ADMIN_FRAME_IDENTITY_HASH_KEY
              valueFrom:
                secretKeyRef:
                  name: {{ $root.Values.identitySecrets.secretName }}
                  key: {{ $root.Values.identitySecrets.hashKeyKey }}
            - name: ADMIN_FRAME_IDENTITY_MFA_SECRET_KEY
              valueFrom:
                secretKeyRef:
                  name: {{ $root.Values.identitySecrets.secretName }}
                  key: {{ $root.Values.identitySecrets.mfaSecretKey }}
            {{- end }}
            {{- if $ccEnabled }}
            - name: CONFIG_API_URL
              {{- if $root.Values.configCenter.apiURL }}
              value: {{ $root.Values.configCenter.apiURL | quote }}
              {{- else }}
              value: "http://{{ include "admin-frame.fullname" $root }}-config:{{ (($root.Values.workloads.config.service).port | default 80) }}"
              {{- end }}
            - name: CONFIG_SERVICE_IDENTITY
              value: {{ ($w.serviceName | default $key) | quote }}
            - name: CONFIGCENTER_ENV
              value: {{ $root.Values.configCenter.env | quote }}
            {{- with $root.Values.configCenter.namespaces }}
            - name: CONFIGCENTER_NAMESPACES
              value: {{ . | quote }}
            {{- end }}
            - name: CONFIGCENTER_CACHE_DIR
              value: {{ $root.Values.configCenter.cacheDir | quote }}
            {{- end }}
            {{- if $installTok }}
            - name: CONFIG_INSTALL_SETUP_TOKEN
              valueFrom:
                secretKeyRef:
                  name: {{ $root.Values.configCenter.installSetupToken.secretName }}
                  key: {{ $root.Values.configCenter.installSetupToken.key | default "setup_token" }}
            {{- end }}
            {{- if $tunnelClient }}
            # 亲和开启时，此Service仅提供注册表查询入口，随后直连目标Pod。
            # 注册表查询失败不能改为向随机副本发送控制请求。
            - name: ROBOT_TUNNEL_INTERNAL_URL
              value: "http://{{ include "admin-frame.fullname" $root }}-tunnel:{{ (($tunnelChart).service).port | default 80 }}"
            - name: ROBOT_TUNNEL_SERVICE_IDENTITY
              value: {{ ($w.serviceName | default $key) | quote }}
            - name: ROBOT_TUNNEL_HEADLESS_HOST
              value: "{{ include "admin-frame.fullname" $root }}-tunnel-headless.{{ $root.Release.Namespace }}.svc"
            - name: ROBOT_TUNNEL_INTERNAL_PORT
              value: {{ $tunnelChart.port | quote }}
            {{- end }}
            {{- if $tunnelServer }}
            - name: ROBOT_TUNNEL_INTERNAL_ALLOWLIST
              value: {{ ((($w.tunnel).internal).allowlist) | default "admin-api:*" | quote }}
            {{- end }}
            {{- if $tunnelTLS }}
            - name: ROBOT_TUNNEL_TLS_CERT
              value: {{ ($w.tunnel.tls.certPath | default "/etc/admin-frame/robot-tunnel/tls.crt") | quote }}
            - name: ROBOT_TUNNEL_TLS_KEY
              value: {{ ($w.tunnel.tls.keyPath | default "/etc/admin-frame/robot-tunnel/tls.key") | quote }}
            {{- end }}
          {{- with $root.Values.envFrom }}
          envFrom:
            {{- toYaml . | nindent 12 }}
          {{- end }}
          volumeMounts:
            - name: config
              mountPath: /etc/admin-frame
              readOnly: true
            - name: tmp
              mountPath: /tmp
            {{- if $root.Values.jwtPublicKey.enabled }}
            - name: jwt-public-key
              mountPath: /etc/admin-frame/jwt
              readOnly: true
            {{- end }}
            {{- if (($root.Values.secretMounts | default dict).enabled) }}
            - name: app-secrets
              mountPath: {{ $root.Values.secretMounts.mountPath }}
              readOnly: true
            {{- end }}
            {{- if $tunnelTLS }}
            - name: robot-tunnel-tls
              mountPath: /etc/admin-frame/robot-tunnel
              readOnly: true
            {{- end }}
            {{- if and $ccEnabled $root.Values.configCenter.cacheVolume }}
            - name: configcenter-cache
              mountPath: {{ $root.Values.configCenter.cacheDir }}
            {{- end }}
      volumes:
        - name: config
          configMap:
            name: {{ include "admin-frame.configMapName" (dict "root" $root "key" $key) }}
        - name: tmp
          emptyDir: {}
        {{- if $root.Values.jwtPublicKey.enabled }}
        - name: jwt-public-key
          secret:
            secretName: {{ $root.Values.jwtPublicKey.secretName }}
            items:
              - key: {{ $root.Values.jwtPublicKey.key }}
                path: public.pem
              {{- if (($root.Values.jwtPrivateKey | default dict).enabled) }}
              - key: {{ $root.Values.jwtPrivateKey.key }}
                path: private.pem
              {{- end }}
        {{- end }}
        {{- if (($root.Values.secretMounts | default dict).enabled) }}
        # ENT-07：多个 Secret 投影到同一目录，文件名即密钥逻辑名（db_dsn 等）。
        - name: app-secrets
          projected:
            defaultMode: 0400
            sources:
              {{- range $root.Values.secretMounts.sources }}
              - secret:
                  name: {{ .secretName }}
                  {{- if .optional }}
                  optional: true
                  {{- end }}
                  items:
                    {{- toYaml .items | nindent 20 }}
              {{- end }}
        {{- end }}
        {{- if $tunnelTLS }}
        - name: robot-tunnel-tls
          secret:
            secretName: {{ $w.tunnel.tls.secretName }}
            defaultMode: 0400
            items:
              - key: {{ $w.tunnel.tls.certKey | default "tls.crt" }}
                path: tls.crt
              - key: {{ $w.tunnel.tls.keyKey | default "tls.key" }}
                path: tls.key
        {{- end }}
        {{- if and $ccEnabled $root.Values.configCenter.cacheVolume }}
        # ADR-0016：本地配置缓存；仅灾备，首次部署须先起 config-api。
        - name: configcenter-cache
          emptyDir: {}
        {{- end }}
      topologySpreadConstraints:
        - maxSkew: 1
          topologyKey: kubernetes.io/hostname
          whenUnsatisfiable: ScheduleAnyway
          labelSelector:
            matchLabels:
              {{- include "admin-frame.selectorLabels" (dict "root" $root "component" $key) | nindent 14 }}
---
{{- end }}
{{- end }}
