{{- define "statusly-agent.name" -}}
{{- if contains "agent" .Release.Name -}}
{{- .Release.Name | trunc 50 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-statusly-agent" .Release.Name | trunc 50 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "statusly-agent.selector" -}}
app.kubernetes.io/name: statusly-agent
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "statusly-agent.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/part-of: statusly
{{ include "statusly-agent.selector" . }}
{{- end -}}
