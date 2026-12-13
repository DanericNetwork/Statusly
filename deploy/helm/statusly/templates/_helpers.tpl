{{- define "statusly.name" -}}
{{- if contains "statusly" .Release.Name -}}
{{- .Release.Name | trunc 50 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-statusly" .Release.Name | trunc 50 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "statusly.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/part-of: statusly
{{- end -}}

{{/* Call with (list . "component"). */}}
{{- define "statusly.selector" -}}
{{- $root := index . 0 -}}
app.kubernetes.io/name: statusly
app.kubernetes.io/instance: {{ $root.Release.Name }}
app.kubernetes.io/component: {{ index . 1 }}
{{- end -}}

{{- define "statusly.backendImage" -}}
{{ .Values.image.backend }}:{{ .Values.image.tag | default .Chart.AppVersion }}
{{- end -}}

{{- define "statusly.secretName" -}}
{{- .Values.existingSecret | default (include "statusly.name" .) -}}
{{- end -}}

{{- define "statusly.passwordKey" -}}
{{- if .Values.postgresql.enabled }}POSTGRES_PASSWORD{{ else }}DATABASE_PASSWORD{{ end -}}
{{- end -}}

{{- define "statusly.databaseUrl" -}}
{{- if .Values.postgresql.enabled -}}
postgres://statusly@{{ include "statusly.name" . }}-postgres:5432/statusly?sslmode=disable
{{- else -}}
{{- required "externalDatabase.url is required when postgresql.enabled is false" .Values.externalDatabase.url -}}
{{- end -}}
{{- end -}}

{{/* Call with (list . "claim suffix" .Values.….persistence). */}}
{{- define "statusly.claim" -}}
{{- $root := index . 0 -}}
{{- $p := index . 2 -}}
{{- $p.existingClaim | default (printf "%s-%s" (include "statusly.name" $root) (index . 1)) -}}
{{- end -}}

{{- define "statusly.scheduling" -}}
{{- with .Values.imagePullSecrets }}
imagePullSecrets:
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
{{- with .Values.affinity }}
affinity:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- end -}}
