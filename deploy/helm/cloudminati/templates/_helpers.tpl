{{- define "cloudminati.fullname" -}}
{{- if contains .Chart.Name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name .Chart.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "cloudminati.selectorLabels" -}}
app.kubernetes.io/name: {{ .Chart.Name }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "cloudminati.labels" -}}
{{ include "cloudminati.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version }}
{{- end -}}

{{- define "cloudminati.image" -}}
{{ .Values.image.repository }}:{{ default .Chart.AppVersion .Values.image.tag }}
{{- end -}}

{{- define "cloudminati.serviceAccount" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "cloudminati.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- default "default" .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{- define "cloudminati.kekSecret" -}}
{{- default (printf "%s-kek" (include "cloudminati.fullname" .)) .Values.kek.existingSecret -}}
{{- end -}}

{{- define "cloudminati.postgresql" -}}
{{- printf "%s-postgresql" (include "cloudminati.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "cloudminati.dbSecret" -}}
{{- if .Values.postgresql.bundled -}}
{{- default (include "cloudminati.postgresql" .) .Values.postgresql.auth.existingSecret -}}
{{- else -}}
{{- default (printf "%s-db" (include "cloudminati.fullname" .)) .Values.externalDatabase.existingSecret -}}
{{- end -}}
{{- end -}}

{{- define "cloudminati.dbSecretKey" -}}
{{- if .Values.postgresql.bundled -}}password{{- else -}}{{ .Values.externalDatabase.existingSecretKey }}{{- end -}}
{{- end -}}

{{- define "cloudminati.databaseURL" -}}
{{- if .Values.postgresql.bundled -}}
{{- printf "postgres://%s@%s:5432/%s?sslmode=disable" .Values.postgresql.auth.username (include "cloudminati.postgresql" .) .Values.postgresql.auth.database -}}
{{- else -}}
{{- .Values.externalDatabase.url -}}
{{- end -}}
{{- end -}}

{{- define "cloudminati.validate" -}}
{{- if not (or .Values.kek.value .Values.kek.existingSecret) }}{{ fail "kek.value or kek.existingSecret is required (generate a key with: cloudminati keys generate)" }}{{ end }}
{{- if and .Values.kek.value .Values.kek.existingSecret }}{{ fail "set kek.value or kek.existingSecret, not both" }}{{ end }}
{{- if and .Values.bootstrapAdmin.email (not .Values.bootstrapAdmin.existingSecret) }}{{ fail "bootstrapAdmin.existingSecret is required with bootstrapAdmin.email" }}{{ end }}
{{- if not .Values.postgresql.bundled }}
{{- if not (regexMatch "^postgres(ql)?://" .Values.externalDatabase.url) }}{{ fail "externalDatabase.url (postgres://…) is required without the bundled PostgreSQL" }}{{ end }}
{{- if regexMatch "^postgres(ql)?://[^/@]*:[^/@]*@" .Values.externalDatabase.url }}{{ fail "put the database password in externalDatabase.password or existingSecret, not in the URL" }}{{ end }}
{{- if not (or .Values.externalDatabase.password .Values.externalDatabase.existingSecret) }}{{ fail "externalDatabase.password or externalDatabase.existingSecret is required" }}{{ end }}
{{- end }}
{{- end -}}

{{/* Pod spec shared by the three components; call with (dict "root" $ "component" "web"). */}}
{{- define "cloudminati.podSpec" -}}
{{- $ := .root -}}
{{- $c := .component -}}
{{- $tls := and (ne $.Values.tls.existingSecret "") (ne $c "worker") -}}
serviceAccountName: {{ include "cloudminati.serviceAccount" $ }}{{ if and $.Values.serviceAccount.create (eq $c "ingest") }}-ingest{{ end }}
automountServiceAccountToken: false
{{- with $.Values.priorityClassName }}
priorityClassName: {{ . }}
{{- end }}
{{- with $.Values.imagePullSecrets }}
imagePullSecrets:
  {{- toYaml . | nindent 2 }}
{{- end }}
securityContext:
  runAsNonRoot: true
  runAsUser: 65532
  runAsGroup: 65532
  fsGroup: 65532
  seccompProfile:
    type: RuntimeDefault
initContainers:
  - name: migrate
    image: {{ include "cloudminati.image" $ }}
    imagePullPolicy: {{ $.Values.image.pullPolicy }}
    args: ["migrate"]
    env:
      {{- include "cloudminati.dbEnv" $ | nindent 6 }}
      - name: CLOUDMINATI_LOG_FORMAT
        value: {{ $.Values.config.logFormat | quote }}
    securityContext:
      {{- include "cloudminati.containerSecurityContext" $ | nindent 6 }}
    resources:
      {{- toYaml $.Values.migrations.resources | nindent 6 }}
    volumeMounts:
      - name: db
        mountPath: /run/secrets/db
        readOnly: true
containers:
  - name: {{ $c }}
    image: {{ include "cloudminati.image" $ }}
    imagePullPolicy: {{ $.Values.image.pullPolicy }}
    args: ["server", "--roles", {{ $c | quote }}]
    env:
      {{- include "cloudminati.dbEnv" $ | nindent 6 }}
      - name: CLOUDMINATI_LOG_LEVEL
        value: {{ $.Values.config.logLevel | quote }}
      - name: CLOUDMINATI_LOG_FORMAT
        value: {{ $.Values.config.logFormat | quote }}
      {{- if and $.Values.kek.retired (ne $c "ingest") }}
      - name: CLOUDMINATI_KEK_RETIRED_FILE
        value: /run/secrets/cloudminati-kek-retired/kek-retired
      {{- end }}
      {{- if eq $c "web" }}
      - name: CLOUDMINATI_COOKIE_SECURE
        value: {{ $.Values.config.cookieSecure | quote }}
      {{- with $.Values.config.trustedProxies }}
      - name: CLOUDMINATI_TRUSTED_PROXIES
        value: {{ join "," . | quote }}
      {{- end }}
      {{- with $.Values.config.awsRoleTemplateURL }}
      - name: CLOUDMINATI_AWS_ROLE_TEMPLATE_URL
        value: {{ . | quote }}
      {{- end }}
      {{- with $.Values.bootstrapAdmin.email }}
      - name: CLOUDMINATI_BOOTSTRAP_ADMIN_EMAIL
        value: {{ . | quote }}
      - name: CLOUDMINATI_BOOTSTRAP_ADMIN_PASSWORD_FILE
        value: /run/secrets/bootstrap/password
      {{- end }}
      {{- end }}
      {{- if eq $c "worker" }}
      - name: CLOUDMINATI_SCANNER_DIR
        value: /scratch
      {{- with $.Values.config.scannerAllowedNetworks }}
      - name: CLOUDMINATI_SCANNER_ALLOWED_NETWORKS
        value: {{ join "," . | quote }}
      {{- end }}
      {{- if $.Values.config.scannerAllowHTTP }}
      - name: CLOUDMINATI_SCANNER_ALLOW_HTTP
        value: "true"
      {{- end }}
      {{- with $.Values.config.syncInterval }}
      - name: CLOUDMINATI_SYNC_INTERVAL
        value: {{ . | quote }}
      {{- end }}
      {{- with $.Values.config.workerConcurrency }}
      - name: CLOUDMINATI_WORKER_CONCURRENCY
        value: {{ . | quote }}
      {{- end }}
      {{- end }}
      {{- if $tls }}
      - name: CLOUDMINATI_TLS_CERT_FILE
        value: /run/secrets/tls/tls.crt
      - name: CLOUDMINATI_TLS_KEY_FILE
        value: /run/secrets/tls/tls.key
      {{- end }}
      {{- with $.Values.env }}
      {{- toYaml . | nindent 6 }}
      {{- end }}
    {{- with $.Values.envFrom }}
    envFrom:
      {{- toYaml . | nindent 6 }}
    {{- end }}
    ports:
      {{- if eq $c "web" }}
      - name: http
        containerPort: 8080
      {{- else if eq $c "ingest" }}
      - name: http
        containerPort: 8081
      {{- end }}
      - name: metrics
        containerPort: 9464
    {{- $port := ternary "metrics" "http" (eq $c "worker") }}
    {{- $scheme := ternary "HTTPS" "HTTP" $tls }}
    {{- if and (ne $c "worker") (semverCompare ">=1.30-0" $.Capabilities.KubeVersion.Version) }}
    # Keeps serving while the Service and the Ingress stop sending requests to the pod.
    lifecycle:
      preStop:
        sleep:
          seconds: 10
    {{- end }}
    readinessProbe:
      httpGet:
        path: /healthz
        port: {{ $port }}
        scheme: {{ $scheme }}
      periodSeconds: 10
    livenessProbe:
      httpGet:
        path: /healthz
        port: {{ $port }}
        scheme: {{ $scheme }}
      periodSeconds: 20
      failureThreshold: 6
    securityContext:
      {{- include "cloudminati.containerSecurityContext" $ | nindent 6 }}
    resources:
      {{- toYaml (index $.Values $c).resources | nindent 6 }}
    volumeMounts:
      - name: db
        mountPath: /run/secrets/db
        readOnly: true
      {{- /* The ingest pods face the agents and never decrypt credentials: no KEK. */}}
      {{- if ne $c "ingest" }}
      - name: kek
        mountPath: /run/secrets/cloudminati-kek
        subPath: kek
        readOnly: true
      {{- if $.Values.kek.retired }}
      - name: kek-retired
        mountPath: /run/secrets/cloudminati-kek-retired
        readOnly: true
      {{- end }}
      {{- end }}
      - name: tmp
        mountPath: /tmp
      {{- if eq $c "worker" }}
      - name: scratch
        mountPath: /scratch
      {{- end }}
      {{- if and (eq $c "web") $.Values.bootstrapAdmin.email }}
      - name: bootstrap
        mountPath: /run/secrets/bootstrap
        readOnly: true
      {{- end }}
      {{- if $tls }}
      - name: tls
        mountPath: /run/secrets/tls
        readOnly: true
      {{- end }}
      {{- with $.Values.extraVolumeMounts }}
      {{- toYaml . | nindent 6 }}
      {{- end }}
volumes:
  - name: db
    secret:
      secretName: {{ include "cloudminati.dbSecret" $ }}
      items:
        - key: {{ include "cloudminati.dbSecretKey" $ }}
          path: password
      defaultMode: 0440
  {{- if ne $c "ingest" }}
  - name: kek
    secret:
      secretName: {{ include "cloudminati.kekSecret" $ }}
      items:
        - key: kek
          path: kek
      defaultMode: 0440
  {{- end }}
  {{- if and $.Values.kek.retired (ne $c "ingest") }}
  - name: kek-retired
    secret:
      secretName: {{ include "cloudminati.kekSecret" $ }}
      items:
        - key: kek-retired
          path: kek-retired
      defaultMode: 0440
  {{- end }}
  - name: tmp
    emptyDir:
      sizeLimit: 256Mi
  {{- if eq $c "worker" }}
  - name: scratch
    emptyDir:
      sizeLimit: {{ $.Values.worker.scratchSize }}
  {{- end }}
  {{- if and (eq $c "web") $.Values.bootstrapAdmin.email }}
  - name: bootstrap
    secret:
      secretName: {{ $.Values.bootstrapAdmin.existingSecret }}
      items:
        - key: password
          path: password
      defaultMode: 0440
  {{- end }}
  {{- if $tls }}
  - name: tls
    secret:
      secretName: {{ $.Values.tls.existingSecret }}
      defaultMode: 0440
  {{- end }}
  {{- with $.Values.extraVolumes }}
  {{- toYaml . | nindent 2 }}
  {{- end }}
{{- with $.Values.nodeSelector }}
nodeSelector:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with $.Values.tolerations }}
tolerations:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with $.Values.affinity }}
affinity:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- end -}}

{{- define "cloudminati.dbEnv" -}}
- name: CLOUDMINATI_DATABASE_URL
  value: {{ include "cloudminati.databaseURL" . | quote }}
- name: CLOUDMINATI_DATABASE_PASSWORD_FILE
  value: /run/secrets/db/password
{{- end -}}

{{- define "cloudminati.containerSecurityContext" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop: ["ALL"]
{{- end -}}
