# dwz-shorturl Helm chart

Deploys the stateless application tier of DWZ ShortURL to Kubernetes:

- **backend** Deployment/Service (Go API + redirect gateway + cron workers + webhook workers)
- **frontend** Deployment/Service (plain Nginx + prebuilt Vue admin/member assets; reverse-proxies all dynamic routes to the Go backend — no PHP)
- **init** Job (Helm `post-install,post-upgrade` hook): runs all SQL migrations, generates
  `config.yaml` into a shared PVC, creates the first administrator, and downloads
  the GeoIP database into the `geoip` PVC
- Optional **Ingress** (`ingress.enabled=true`)

External **MySQL 8** and **Redis** are required — point `database.host` / `redis.host` at your
managed services or a MySQL/Redis chart.

## Install

```bash
helm upgrade --install dwz deploy/helm/dwz-shorturl \
  --namespace dwz --create-namespace \
  --set database.host=mysql.dwz.svc.cluster.local \
  --set database.password='<db-password>' \
  --set redis.host=redis.dwz.svc.cluster.local \
  --set admin.password='<AdminPassword123>' \
  --set appSecretKey="$(openssl rand -hex 32)" \
  --set publicBaseUrl='https://s.example.com' \
  --set ingress.enabled=true \
  --set ingress.host='s.example.com'
```

Or copy `values.yaml`, fill in credentials (keep it out of version control), and run:

```bash
helm upgrade --install dwz deploy/helm/dwz-shorturl -f my-values.yaml
```

Then open `https://s.example.com/admin/` and log in with the `admin.username` account. The initial
password lives in the release Secret:

```bash
kubectl -n dwz get secret dwz-dwz-shorturl-env -o jsonpath='{.data.ADMIN_PASSWORD}' | base64 -d
```

## Values

| Key | Description | Default |
|---|---|---|
| `image.prefix` | Image repository prefix (images are `<prefix>-init`, `-backend`, `-web`) | `ghcr.io/motao123/dwz-shorturl` |
| `image.tag` | Image tag; defaults to the chart `appVersion` | `""` |
| `publicBaseUrl` | Public base URL used to build short links | `http://localhost` |
| `trustedProxies` | JSON array of trusted proxy CIDRs (Go `SetTrustedProxies`) | localhost + RFC1918 + pod CIDRs |
| `database.host/port/name/user/password` | External MySQL 8 connection (password required) | `mysql:3306`, `dwz`, `dwz` |
| `redis.host/port/password` | External Redis connection | `redis:6379` |
| `admin.username/email/password/resetPassword` | First administrator (password required, min 8 chars) | `admin`, `admin@localhost` |
| `appSecretKey` | Shared JWT/member secret (required, keep stable across upgrades) | `""` |
| `smtp.*` | Optional outgoing mail settings | disabled |
| `geoip.downloadUrl` | Override the GeoIP database download URL (air-gapped clusters) | upstream ip2region v1 mirror |
| `persistence.accessModes` | Access modes for the `config` and `geoip` PVCs | `[ReadWriteOnce]` |
| `persistence.storageClassName` | Storage class for both PVCs | cluster default |
| `ingress.*` | Optional Ingress for the frontend Service | disabled |
| `replicaCount` | Replicas for backend and frontend Deployments | `1` |

## Notes & caveats

- **PVC access mode**: the init Job, backend and frontend share the `config` PVC and the backend
  reads the `geoip` PVC. `ReadWriteOnce` works on single-node clusters (kind/k3s/minikube) and
  single-node scheduling; on multi-node clusters use a storage class that supports
  `ReadWriteMany` (NFS/CephFS/cloud RWX) or pin the pods with `nodeSelector`/`affinity`.
- **Init hook**: migrations/admin creation/GeoIP download run in the `init` Job on install and
  every upgrade. The backend pod waits in an init container until `config.yaml` exists (the nginx-only frontend does not read it). If a pod
  stays in `Init:wait-config`, inspect `kubectl logs job/<release>-dwz-shorturl-init`.
- **Upgrades**: keep `appSecretKey` stable (rotating it invalidates admin/member sessions and
  password-protected link cookies) and keep the `config`/`geoip` PVCs (do not `helm uninstall`
  with PVC deletion unless you also want to reset generated config).
- **Backups**: the chart does not schedule MySQL backups. Use your platform's database backup
  tooling, or run `deploy/backup.sh` from a CronJob against the database.
- **Validation**: `helm lint deploy/helm/dwz-shorturl` and `helm template` are used in review;
  the chart renders Secret, 2 PVCs, 2 Deployments, 2 Services, optional Ingress and the init Job.
