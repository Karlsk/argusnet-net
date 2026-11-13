/**
 * Batfish 仿真包导出 API
 *
 * GET /api/v1/snapshot/:name/batfish-export
 * 返回 application/zip 二进制流，直接触发浏览器下载
 */

/** 下载快照对应的 Batfish 仿真 ZIP 包 */
export async function downloadBatfishExport(snapshotName: string): Promise<void> {
  const token = localStorage.getItem('auth_token');
  const headers: Record<string, string> = {};
  if (token) {
    headers['Authorization'] = `Bearer ${token}`;
  }

  const res = await fetch(`/api/v1/snapshot/${encodeURIComponent(snapshotName)}/batfish-export`, {
    method: 'GET',
    headers,
  });

  if (!res.ok) {
    // 尝试解析错误信息
    let errMsg = `导出失败 (HTTP ${res.status})`;
    try {
      const json = await res.json();
      if (json.message) errMsg = json.message;
    } catch {
      // ignore parse error
    }
    throw new Error(errMsg);
  }

  // 从 Content-Disposition 解析文件名，回退到默认值
  const disposition = res.headers.get('Content-Disposition') || '';
  const filenameMatch = disposition.match(/filename="?([^";]+)"?/);
  const filename = filenameMatch ? filenameMatch[1] : `batfish_${snapshotName}.zip`;

  const blob = await res.blob();
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(url);
}

