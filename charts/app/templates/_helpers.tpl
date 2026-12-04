{{- define "app.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "app.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "app.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
app.kubernetes.io/name: {{ include "app.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{- define "app.selectorLabels" -}}
app.kubernetes.io/name: {{ include "app.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "app.podSpec" -}}
{{- if .Values.serviceAccountName }}
serviceAccountName: {{ .Values.serviceAccountName }}
{{- end }}
containers:
  - name: {{ .Release.Name }}
    image: "{{ .Values.image.repository }}:{{ .Values.image.tag }}"
    imagePullPolicy: {{ .Values.image.pullPolicy }}
    {{- with .Values.command }}
    command:
      {{- toYaml . | nindent 6 }}
    {{- end }}
    {{- with .Values.args }}
    args:
      {{- toYaml . | nindent 6 }}
    {{- end }}
    ports:
      {{- range .Values.ports }}
      - name: {{ .name }}
        containerPort: {{ .containerPort }}
        protocol: {{ default "TCP" .protocol }}
      {{- end }}
      {{- if .Values.zap.enabled }}
      - name: zap
        containerPort: {{ .Values.zap.port }}
        protocol: TCP
      {{- end }}
    {{- if .Values.env }}
    env:
      {{- range $k, $v := .Values.env }}
      - name: {{ $k }}
        value: {{ $v | quote }}
      {{- end }}
    {{- end }}
    {{- with .Values.envFrom }}
    envFrom:
      {{- toYaml . | nindent 6 }}
    {{- end }}
    {{- if .Values.probes.liveness.enabled }}
    livenessProbe:
      {{- if .Values.probes.liveness.tcpSocket }}
      tcpSocket:
        port: {{ .Values.probes.liveness.port }}
      {{- else }}
      httpGet:
        path: {{ .Values.probes.liveness.path }}
        port: {{ .Values.probes.liveness.port }}
      {{- end }}
      initialDelaySeconds: {{ .Values.probes.liveness.initialDelaySeconds }}
      periodSeconds: {{ .Values.probes.liveness.periodSeconds }}
    {{- end }}
    {{- if .Values.probes.readiness.enabled }}
    readinessProbe:
      {{- if .Values.probes.readiness.tcpSocket }}
      tcpSocket:
        port: {{ .Values.probes.readiness.port }}
      {{- else }}
      httpGet:
        path: {{ .Values.probes.readiness.path }}
        port: {{ .Values.probes.readiness.port }}
      {{- end }}
      initialDelaySeconds: {{ .Values.probes.readiness.initialDelaySeconds }}
      periodSeconds: {{ .Values.probes.readiness.periodSeconds }}
    {{- end }}
    {{- if or .Values.persistence.enabled (gt (len .Values.configFiles) 0) }}
    volumeMounts:
      {{- if .Values.persistence.enabled }}
      - name: data
        mountPath: {{ .Values.persistence.mountPath }}
      {{- end }}
      {{- if gt (len .Values.configFiles) 0 }}
      - name: config
        mountPath: {{ .Values.configMountPath }}
        readOnly: true
      {{- end }}
    {{- end }}
    {{- with .Values.resources }}
    resources:
      {{- toYaml . | nindent 6 }}
    {{- end }}
{{- if or (gt (len .Values.configFiles) 0) (and .Values.persistence.enabled (eq .Values.kind "Deployment")) }}
volumes:
  {{- if gt (len .Values.configFiles) 0 }}
  - name: config
    configMap:
      name: {{ include "app.fullname" . }}-config
  {{- end }}
  {{- if and .Values.persistence.enabled (eq .Values.kind "Deployment") }}
  - name: data
    emptyDir: {}
  {{- end }}
{{- end }}
{{- with .Values.topologySpreadConstraints }}
topologySpreadConstraints:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .Values.nodeSelector }}
nodeSelector:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .Values.tolerations }}
tolerations:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- end -}}
