{{- define "dwz.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "dwz.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "dwz.selectorLabels" -}}
app.kubernetes.io/name: {{ include "dwz.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "dwz.labels" -}}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{ include "dwz.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{- define "dwz.imageTag" -}}
{{- default .Chart.AppVersion .Values.image.tag -}}
{{- end -}}

{{- define "dwz.envSecretName" -}}
{{- printf "%s-env" (include "dwz.fullname" .) -}}
{{- end -}}

{{- define "dwz.configClaimName" -}}
{{- printf "%s-config" (include "dwz.fullname" .) -}}
{{- end -}}

{{- define "dwz.geoipClaimName" -}}
{{- printf "%s-geoip" (include "dwz.fullname" .) -}}
{{- end -}}

{{- define "dwz.backendServiceName" -}}
{{- printf "%s-backend" (include "dwz.fullname" .) -}}
{{- end -}}

{{- define "dwz.frontendServiceName" -}}
{{- printf "%s-frontend" (include "dwz.fullname" .) -}}
{{- end -}}

{{- define "dwz.imagePullSecrets" -}}
{{- with .Values.imagePullSecrets }}
imagePullSecrets:
{{- toYaml . | nindent 2 }}
{{- end }}
{{- end -}}
