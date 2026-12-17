import client from './client';

export const devicesPath = '/api/v1/cmdb/devices';

export interface ManualDevice {
  serial_number: string;
  hostname: string;
  management_ip: string;
  device_type: string;
  vendor?: string;
  model?: string;
  os_version?: string;
  is_manual_locked?: boolean;
  locked_fields?: string[];
  ssh_credential_id?: number;
}

export interface DeviceAsset {
  device_uri: string;
  source_mode: string;
  controller: boolean;
  manual?: ManualDevice;
  effective: ManualDevice & { status?: string };
}

export async function listDevices(source: string) {
  const res = await client.get<DeviceAsset[]>(devicesPath, { params: { source_mode: source } });
  return res.data;
}

export function saveDevice(device: ManualDevice, editing: boolean, overwrite: boolean) {
  if (editing) return client.put(devicesPath + '/' + encodeURIComponent(device.serial_number), device);
  return client.post(devicesPath, device, { params: { overwrite } });
}

export function deleteDevice(uri: string) {
  return client.delete(devicesPath + '/' + encodeURIComponent(uri));
}

export interface Preview {
  items: ManualDevice[];
  row_errors: { row: number; field: string; message: string }[];
}

export interface BatchResult {
  inserted: number;
  updated: number;
}

export async function uploadDevices<T extends Preview | BatchResult>(
  file: File, dryRun: boolean, overwrite: boolean,
) {
  const json = /\.json$/i.test(file.name);
  const data = new FormData();
  if (!json) data.append('file', file);
  const res = await client.post<T>(devicesPath + '/import', json ? file : data, {
    params: { dry_run: dryRun, overwrite },
    headers: { 'Content-Type': json ? 'application/json' : 'multipart/form-data' },
  });
  return res.data;
}

export async function downloadTemplate() {
  const res = await client.get<Blob>(devicesPath + '/import-template', { responseType: 'blob' });
  const link = document.createElement('a');
  link.href = URL.createObjectURL(res.data);
  link.download = 'devices.csv';
  link.click();
  setTimeout(() => URL.revokeObjectURL(link.href), 1000);
}
