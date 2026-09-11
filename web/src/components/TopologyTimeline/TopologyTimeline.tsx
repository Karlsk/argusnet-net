import { useMemo } from 'react';
import { Button, Slider, Select, Tooltip } from 'antd';
import {
  CaretRightOutlined,
  PauseOutlined,
  StepBackwardOutlined,
  StepForwardOutlined,
  FastBackwardOutlined,
  FastForwardOutlined,
  CloseOutlined,
  ClockCircleOutlined,
  FireOutlined,
  CheckCircleOutlined,
} from '@ant-design/icons';
import dayjs from 'dayjs';
import type { TopologyTimelineItem, TopologyTimelineEvent } from '../../api/types';
import './TopologyTimeline.css';

export interface TopologyTimelineProps {
  timeline: TopologyTimelineItem[];
  currentIndex: number;
  onIndexChange: (index: number) => void;
  isPlaying: boolean;
  onTogglePlay: () => void;
  speed: number;
  onSpeedChange: (speed: number) => void;
  events?: TopologyTimelineEvent[];
  diffSummary?: {
    addedNodes: number;
    removedNodes: number;
    modifiedNodes: number;
    addedRels: number;
    removedRels: number;
  };
  onExit: () => void;
}

export default function TopologyTimeline({
  timeline,
  currentIndex,
  onIndexChange,
  isPlaying,
  onTogglePlay,
  speed,
  onSpeedChange,
  events = [],
  diffSummary,
  onExit,
}: TopologyTimelineProps) {
  const currentItem = timeline[currentIndex] || null;
  const total = timeline.length;

  // 将 Incident 事件映射到时间轴上的离散点（匹配距离事件最近的快照帧）
  const eventPins = useMemo(() => {
    if (!events.length || !timeline.length) return [];
    return events.map((ev) => {
      const evTime = dayjs(ev.timestamp).valueOf();
      // 寻找时间最接近的快照帧
      let closestIdx = 0;
      let minDiff = Infinity;
      timeline.forEach((item, idx) => {
        const itemTime = dayjs(item.timestamp).valueOf();
        const diff = Math.abs(itemTime - evTime);
        if (diff < minDiff) {
          minDiff = diff;
          closestIdx = idx;
        }
      });
      return {
        event: ev,
        frameIndex: closestIdx,
        percent: total > 1 ? (closestIdx / (total - 1)) * 100 : 0,
      };
    });
  }, [events, timeline, total]);

  const handlePrev = () => {
    if (currentIndex > 0) {
      onIndexChange(currentIndex - 1);
    }
  };

  const handleNext = () => {
    if (currentIndex < total - 1) {
      onIndexChange(currentIndex + 1);
    }
  };

  const handleFirst = () => {
    if (total > 0) onIndexChange(0);
  };

  const handleLast = () => {
    if (total > 0) onIndexChange(total - 1);
  };

  return (
    <div className="topo-timeline-wrapper">
      <div className="topo-timeline-bar">
        {/* 顶部信息与控制 */}
        <div className="topo-timeline-header">
          <div className="topo-timeline-info">
            <span
              className={`topo-timeline-badge ${
                currentItem?.is_current || currentIndex === total - 1 ? 'realtime' : ''
              }`}
            >
              <ClockCircleOutlined />
              {currentItem?.is_current || currentIndex === total - 1
                ? '实时网络态'
                : `历史回放 [帧 ${currentIndex + 1}/${total}]`}
            </span>
            <span className="topo-timeline-time">
              {currentItem
                ? dayjs(currentItem.timestamp).format('YYYY-MM-DD HH:mm:ss')
                : '-'}
            </span>
            {currentItem?.description && (
              <span className="topo-timeline-desc" title={currentItem.description}>
                ({currentItem.description})
              </span>
            )}
          </div>

          <div className="topo-timeline-controls">
            <Select
              size="small"
              value={speed}
              onChange={onSpeedChange}
              style={{ width: 76 }}
              options={[
                { label: '0.5x', value: 0.5 },
                { label: '1.0x', value: 1.0 },
                { label: '2.0x', value: 2.0 },
                { label: '4.0x', value: 4.0 },
              ]}
            />
            <Button
              className="topo-timeline-btn"
              size="small"
              icon={<FastBackwardOutlined />}
              onClick={handleFirst}
              disabled={currentIndex === 0}
              title="跳转至首帧"
            />
            <Button
              className="topo-timeline-btn"
              size="small"
              icon={<StepBackwardOutlined />}
              onClick={handlePrev}
              disabled={currentIndex === 0}
              title="上一帧"
            />
            <Button
              className="topo-timeline-btn primary"
              size="small"
              icon={isPlaying ? <PauseOutlined /> : <CaretRightOutlined />}
              onClick={onTogglePlay}
            >
              {isPlaying ? '暂停' : '播放'}
            </Button>
            <Button
              className="topo-timeline-btn"
              size="small"
              icon={<StepForwardOutlined />}
              onClick={handleNext}
              disabled={currentIndex >= total - 1}
              title="下一帧"
            />
            <Button
              className="topo-timeline-btn"
              size="small"
              icon={<FastForwardOutlined />}
              onClick={handleLast}
              disabled={currentIndex >= total - 1}
              title="跳转至最新"
            />
            <Button
              type="text"
              size="small"
              icon={<CloseOutlined />}
              onClick={onExit}
              style={{ color: '#94a3b8', marginLeft: 8 }}
              title="退出回放模式"
            />
          </div>
        </div>

        {/* 进度条与事件标记 Pins */}
        <div className="topo-timeline-slider-box">
          {total > 1 ? (
            <Slider
              min={0}
              max={total - 1}
              step={1}
              value={currentIndex}
              onChange={(val) => onIndexChange(val)}
              tooltip={{
                formatter: (val) => {
                  const item = timeline[val as number];
                  if (!item) return '';
                  return `${dayjs(item.timestamp).format('HH:mm:ss')} (${item.snapshot_name})`;
                },
              }}
            />
          ) : (
            <div style={{ height: 16 }} />
          )}

          {/* 事件 Pins */}
          {eventPins.map((pin, idx) => (
            <div
              key={pin.event.id || idx}
              className="topo-timeline-event-marker"
              style={{ left: `${pin.percent}%` }}
              onClick={() => onIndexChange(pin.frameIndex)}
            >
              <Tooltip
                title={
                  <div className="topo-timeline-event-card">
                    <div style={{ fontWeight: 600, color: '#f87171' }}>
                      <FireOutlined /> {pin.event.title}
                    </div>
                    <div>等级: {pin.event.severity.toUpperCase()}</div>
                    <div>
                      时间: {dayjs(pin.event.timestamp).format('YYYY-MM-DD HH:mm:ss')}
                    </div>
                    {pin.event.related_node && <div>影响节点: {pin.event.related_node}</div>}
                    <div style={{ fontSize: 10, color: '#60a5fa', marginTop: 4 }}>
                      👉 点击直接跳转至此时刻快照
                    </div>
                  </div>
                }
              >
                <span className="topo-timeline-pin-badge">
                  {pin.event.severity === 'critical' ? '🔥' : '⚠️'}
                </span>
              </Tooltip>
            </div>
          ))}
        </div>

        {/* 底部帧信息与变动摘要统计 */}
        <div className="topo-timeline-stats-row">
          <div>
            <span>
              节点: <strong style={{ color: '#93c5fd' }}>{currentItem?.node_count ?? 0}</strong>
            </span>
            <span style={{ marginLeft: 12 }}>
              链路: <strong style={{ color: '#93c5fd' }}>{currentItem?.rel_count ?? 0}</strong>
            </span>
            <span style={{ marginLeft: 16, color: '#64748b' }}>
              快照 ID: {currentItem?.snapshot_name ?? '-'}
            </span>
          </div>

          {diffSummary && (
            <div className="topo-diff-summary">
              {diffSummary.addedNodes > 0 && (
                <span className="topo-diff-pill added">
                  +{diffSummary.addedNodes} 节点
                </span>
              )}
              {diffSummary.removedNodes > 0 && (
                <span className="topo-diff-pill removed">
                  -{diffSummary.removedNodes} 节点
                </span>
              )}
              {diffSummary.modifiedNodes > 0 && (
                <span className="topo-diff-pill modified">
                  ~{diffSummary.modifiedNodes} 属性变更
                </span>
              )}
              {diffSummary.addedRels > 0 && (
                <span className="topo-diff-pill added">
                  +{diffSummary.addedRels} 连线
                </span>
              )}
              {diffSummary.removedRels > 0 && (
                <span className="topo-diff-pill removed">
                  -{diffSummary.removedRels} 连线
                </span>
              )}
              {diffSummary.addedNodes === 0 &&
                diffSummary.removedNodes === 0 &&
                diffSummary.modifiedNodes === 0 &&
                diffSummary.addedRels === 0 &&
                diffSummary.removedRels === 0 && (
                  <span style={{ color: '#64748b', fontSize: 11 }}>
                    <CheckCircleOutlined /> 与前一帧结构一致
                  </span>
                )}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
