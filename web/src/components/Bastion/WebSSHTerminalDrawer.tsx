import { useEffect, useRef, useState, useCallback } from 'react';
import { Drawer, Space, Tag, Button, Tooltip, Alert, Typography, message } from 'antd';
import {
  CodeOutlined,
  ReloadOutlined,
  DisconnectOutlined,
  CopyOutlined,
} from '@ant-design/icons';
import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import '@xterm/xterm/css/xterm.css';
import { buildWebSSHUrl, issueWebSSHTicket, normalizeDeviceUid } from '../../api/bastion';

const { Text } = Typography;

export interface WebSSHTerminalDrawerProps {
  deviceUid: string;
  hostname: string;
  open: boolean;
  presetCli?: string;
  onClose: () => void;
}

type ConnStatus = 'idle' | 'connecting' | 'connected' | 'disconnected' | 'error';

export default function WebSSHTerminalDrawer({
  deviceUid,
  hostname,
  open,
  presetCli,
  onClose,
}: WebSSHTerminalDrawerProps) {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const termRef = useRef<Terminal | null>(null);
  const fitRef = useRef<FitAddon | null>(null);
  const wsRef = useRef<WebSocket | null>(null);
  const [status, setStatus] = useState<ConnStatus>('idle');
  const [errorMsg, setErrorMsg] = useState<string | null>(null);
  const [reconnectSeq, setReconnectSeq] = useState(0);

  const normalizedUid = normalizeDeviceUid(deviceUid);

  const closeActiveConnection = useCallback(() => {
    const ws = wsRef.current;
    wsRef.current = null;
    if (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING)) {
      ws.close(1000, 'user closed drawer');
    }
  }, []);

  useEffect(() => {
    if (!open || !normalizedUid) {
      closeActiveConnection();
      setStatus('idle');
      setErrorMsg(null);
      return;
    }

    let cancelled = false;
    let resizeObserver: ResizeObserver | null = null;
    let term: Terminal | null = null;
    let fitAddon: FitAddon | null = null;
    let dataDisposable: { dispose: () => void } | null = null;

    const sendResize = () => {
      const ws = wsRef.current;
      if (!fitAddon || !term) return;
      try {
        fitAddon.fit();
      } catch {
        return;
      }
      if (ws && ws.readyState === WebSocket.OPEN) {
        ws.send(
          JSON.stringify({
            type: 'resize',
            cols: term.cols,
            rows: term.rows,
          })
        );
      }
    };

    const initAndConnect = async () => {
      // 等待 AntD Drawer DOM 容器挂载就绪
      await new Promise((resolve) => window.requestAnimationFrame(() => resolve(undefined)));
      if (cancelled || !containerRef.current) return;

      term = new Terminal({
        cursorBlink: true,
        fontSize: 13,
        fontFamily: 'Menlo, Monaco, "Cascadia Code", Consolas, monospace',
        scrollback: 5000,
        theme: {
          background: '#0d1117',
          foreground: '#e6edf3',
          cursor: '#58a6ff',
          selectionBackground: 'rgba(88, 166, 255, 0.35)',
        },
      });
      fitAddon = new FitAddon();
      term.loadAddon(fitAddon);
      term.open(containerRef.current);
      fitAddon.fit();

      termRef.current = term;
      fitRef.current = fitAddon;

      term.writeln(`\x1b[36m[ArgusNet WebSSH]\x1b[0m 正在为设备 ${hostname || normalizedUid} 申请一次性连接票据...`);
      setStatus('connecting');
      setErrorMsg(null);

      try {
        const ticketRes = await issueWebSSHTicket(normalizedUid);
        if (cancelled) return;

        const cols = term.cols || 120;
        const rows = term.rows || 36;
        const wsUrl = buildWebSSHUrl(normalizedUid, ticketRes.ticket, cols, rows);

        const ws = new WebSocket(wsUrl);
        wsRef.current = ws;

        ws.onopen = () => {
          if (cancelled) {
            ws.close();
            return;
          }
          setStatus('connected');
          term?.writeln('\x1b[32m[已连接独立直连 SSH 终端，操作全程录屏审计]\x1b[0m\r\n');
          term?.focus();
          sendResize();
        };

        ws.onmessage = (evt) => {
          if (typeof evt.data === 'string') {
            term?.write(evt.data);
          } else if (evt.data instanceof Blob) {
            evt.data.text().then((text) => term?.write(text));
          }
        };

        ws.onerror = () => {
          if (cancelled) return;
          setStatus('error');
          setErrorMsg('WebSSH 连接发生错误，请确认目标设备已绑定有效 SSH 凭据与管理 IP');
        };

        ws.onclose = (evt) => {
          if (cancelled) return;
          wsRef.current = null;
          setStatus((prev) => (prev === 'error' ? 'error' : 'disconnected'));
          term?.writeln(
            `\r\n\x1b[33m[终端连接已关闭 code=${evt.code}${evt.reason ? ` reason=${evt.reason}` : ''}]\x1b[0m`
          );
        };

        dataDisposable = term.onData((data) => {
          if (ws.readyState === WebSocket.OPEN) {
            ws.send(JSON.stringify({ type: 'input', data }));
          }
        });

        resizeObserver = new ResizeObserver(() => {
          sendResize();
        });
        resizeObserver.observe(containerRef.current);
      } catch (err) {
        if (cancelled) return;
        const errText = err instanceof Error ? err.message : String(err);
        setStatus('error');
        setErrorMsg(errText);
        term.writeln(`\x1b[31m[建连失败] ${errText}\x1b[0m`);
      }
    };

    initAndConnect();

    return () => {
      cancelled = true;
      resizeObserver?.disconnect();
      dataDisposable?.dispose();
      closeActiveConnection();
      term?.dispose();
      termRef.current = null;
      fitRef.current = null;
    };
  }, [open, normalizedUid, hostname, reconnectSeq, closeActiveConnection]);

  const handlePastePresetCli = () => {
    const cli = presetCli?.trim();
    if (!cli) return;
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) {
      message.warning('当前终端未连接，请先等待建连成功');
      return;
    }
    const payload = cli.endsWith('\n') || cli.endsWith('\r') ? cli : `${cli}\r`;
    ws.send(JSON.stringify({ type: 'input', data: payload }));
    termRef.current?.focus();
    message.success('已粘贴预设 CLI 至终端');
  };

  const handleDisconnect = () => {
    closeActiveConnection();
    setStatus('disconnected');
  };

  const handleReconnect = () => {
    closeActiveConnection();
    setReconnectSeq((seq) => seq + 1);
  };

  const statusTag = (() => {
    switch (status) {
      case 'connecting':
        return <Tag color="processing">正在建连</Tag>;
      case 'connected':
        return <Tag color="success">已连接</Tag>;
      case 'disconnected':
        return <Tag color="default">已断开</Tag>;
      case 'error':
        return <Tag color="error">连接异常</Tag>;
      default:
        return <Tag>未连接</Tag>;
    }
  })();

  return (
    <Drawer
      title={
        <Space size={10}>
          <CodeOutlined style={{ color: '#58a6ff' }} />
          <span>WebSSH 终端</span>
          <Text strong>{hostname || normalizedUid}</Text>
          <Text code style={{ fontSize: 12 }}>
            {normalizedUid}
          </Text>
          {statusTag}
        </Space>
      }
      placement="bottom"
      height="68vh"
      open={open}
      onClose={onClose}
      destroyOnClose
      zIndex={1100}
      extra={
        <Space size={8}>
          {presetCli && presetCli.trim() !== '' && (
            <Tooltip title={<pre style={{ margin: 0, fontSize: 12 }}>{presetCli}</pre>}>
              <Button
                type="primary"
                size="small"
                icon={<CopyOutlined />}
                disabled={status !== 'connected'}
                onClick={handlePastePresetCli}
              >
                一键粘贴至终端
              </Button>
            </Tooltip>
          )}
          <Button
            size="small"
            icon={<ReloadOutlined />}
            onClick={handleReconnect}
            loading={status === 'connecting'}
          >
            重新连接
          </Button>
          <Button
            size="small"
            danger
            icon={<DisconnectOutlined />}
            disabled={status !== 'connected' && status !== 'connecting'}
            onClick={handleDisconnect}
          >
            断开
          </Button>
        </Space>
      }
      styles={{
        body: {
          padding: 12,
          background: '#0d1117',
          display: 'flex',
          flexDirection: 'column',
          gap: 8,
          overflow: 'hidden',
        },
      }}
    >
      {errorMsg && (
        <Alert
          type="error"
          showIcon
          message={errorMsg}
          closable
          onClose={() => setErrorMsg(null)}
        />
      )}
      <div
        ref={containerRef}
        style={{
          flex: 1,
          width: '100%',
          minHeight: 280,
          overflow: 'hidden',
          borderRadius: 6,
        }}
      />
    </Drawer>
  );
}
