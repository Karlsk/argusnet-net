# Data Model & SQL Impact: `P2_spec_04b` (`V1-1E`)

## 1. Existing Tables Reused (Zero New Migrations)
Reuses `000022_device_ext_and_ssh_creds`:
- `ssh_credentials`:
  - `created_by = 'controller_sync'` identifies credentials managed by `FullSync`.
  - `cred_name` format: `sync:<connector_name>:<username>:<sha256_12hex>`.
  - `UpsertSyncedCredential`: `ON CONFLICT (cred_name) DO UPDATE` only updates columns when `ssh_credentials.created_by = 'controller_sync'`, never overwriting manually created credentials with the same name.
- `device_ext_attrs`:
  - `updated_by = 'controller_sync'` identifies rows created by `FullSync`.
  - `BindSyncedDeviceCredential`: `ON CONFLICT (device_uid) DO UPDATE` updates ONLY `ssh_credential_id`, `updated_by` (if empty), and `updated_at` `WHERE ssh_credential_id IS NULL OR updated_by IN ('', 'controller_sync')`, preserving `mgmt_ip_override`, `site_location`, `owner_team`, and `custom_tags_jsonb` untouched. Returns `(false, nil)` on `pgx.ErrNoRows` (manual binding protected).

## 2. In-Memory Deduplication Cache (Per `FullSync`)
- `syncedCredIDs map[string]int64` keyed by `credName` (which embeds 6-byte SHA-256 fingerprint of `connectorName|username|authType|port|privLevel|plainSecret`): prevents redundant AES-GCM encryptions and PG upserts when hundreds of devices share identical credentials.
