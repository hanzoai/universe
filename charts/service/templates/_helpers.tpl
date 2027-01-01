{{- define "service.imageRef" -}}
{{- $repo := .repository -}}
{{- $tag := .tag -}}
{{- $digest := .digest -}}
{{- if $digest -}}
{{- printf "%s:%s@%s" $repo $tag $digest -}}
{{- else -}}
{{- printf "%s:%s" $repo $tag -}}
{{- end -}}
{{- end -}}

{{- define "service.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .root.Chart.Name .root.Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
app.kubernetes.io/name: {{ .name }}
app.kubernetes.io/instance: {{ .root.Release.Name }}-{{ .name }}
app.kubernetes.io/part-of: hanzo-universe
app.kubernetes.io/managed-by: {{ .root.Release.Service }}
hanzo.ai/profile: {{ .root.Values.profile | default "default" }}
{{- end -}}

{{- define "service.selectorLabels" -}}
app.kubernetes.io/name: {{ .name }}
app.kubernetes.io/instance: {{ .root.Release.Name }}-{{ .name }}
{{- end -}}

{{- define "service.systemdUnit" -}}
{{- $name := .name -}}
{{- $svc := .svc -}}
{{- $defaults := .root.Values.defaults -}}
{{- $binary := default (printf "/usr/local/bin/hanzo-%s" $name) $svc.binary -}}
[Unit]
Description=Hanzo Universe Service ({{ $name }})
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User={{ default $defaults.nativeUser ($svc.native).user }}
Group={{ default $defaults.nativeGroup ($svc.native).group }}
{{- if ($svc.persistence).enabled }}
StateDirectory=hanzo/{{ $name }}
WorkingDirectory={{ default (printf "%s/%s" $defaults.nativeDataRoot $name) ($svc.native).workingDir }}
{{- end }}
{{- range $k, $v := $svc.env }}
Environment="{{ $k }}={{ $v }}"
{{- end }}
ExecStart={{ $binary }}{{- range $svc.args }} {{ . }}{{- end }}
Restart=always
RestartSec=3
LimitNOFILE=65536
NoNewPrivileges=true
ProtectSystem=strict
PrivateTmp=true
{{- if ($svc.persistence).enabled }}
ReadWritePaths={{ default (printf "%s/%s" $defaults.nativeDataRoot $name) ($svc.native).workingDir }}
{{- end }}

[Install]
WantedBy=multi-user.target
{{- end -}}

{{- define "service.composeService" -}}
{{- $name := .name -}}
{{- $svc := .svc -}}
{{ $name }}:
  image: {{ include "service.imageRef" $svc.image }}
  user: "1000:1000"
  security_opt:
    - no-new-privileges:true
  restart: unless-stopped
  {{- with $svc.command }}
  entrypoint:
    {{- toYaml . | nindent 4 }}
  {{- end }}
  {{- with $svc.args }}
  command:
    {{- toYaml . | nindent 4 }}
  {{- end }}
  {{- if or $svc.ports ($svc.zap).enabled }}
  ports:
    {{- range $svc.ports }}
    - "{{ .containerPort }}:{{ .containerPort }}/{{ lower (default "tcp" .protocol) }}"
    {{- end }}
    {{- if ($svc.zap).enabled }}
    - "{{ $svc.zap.port }}:{{ $svc.zap.port }}/tcp"
    {{- end }}
  {{- end }}
  {{- if $svc.env }}
  environment:
    {{- range $k, $v := $svc.env }}
    {{ $k }}: {{ $v | quote }}
    {{- end }}
  {{- end }}
  {{- if ($svc.persistence).enabled }}
  volumes:
    - {{ $name }}-data:{{ default "/data" $svc.persistence.mountPath }}
  {{- end }}
{{- end -}}
