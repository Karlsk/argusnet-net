import React, { useState } from 'react';
import { Tag } from 'antd';
import {
  DownOutlined,
  UpOutlined,
  BulbOutlined,
} from '@ant-design/icons';

// 涵盖当前与未来主流大模型及 Agent 的内部思考、推理、便签、反思标签
const THINKING_TAGS = 'think|thought|reasoning|reflection|scratchpad|inner_monologue|analysis';

export interface ParsedAIReasoning {
  /** 提取出的内部思考推导演绎链 */
  thinking: string;
  /** 清洗干净的正式业务结论 */
  conclusion: string;
  /** 是否包含思维链 */
  hasThinking: boolean;
}

/**
 * 工业级全兼容解析函数：
 * 1. 兼容多种标签（think/thought/reasoning/reflection 等）
 * 2. 兼容标签带参数与大小写 (<thought stage="triage">)
 * 3. 兼容流式输出截断或未闭合标签
 * 4. 兼容 Markdown 代码块风格 (```thought ... ```)
 */
export function parseAIReasoningText(rawText: string = ''): ParsedAIReasoning {
  if (!rawText || typeof rawText !== 'string') {
    return { thinking: '', conclusion: '', hasThinking: false };
  }

  let text = rawText.trim();
  const collectedThoughts: string[] = [];

  // 1. 匹配 XML/HTML 风格标签（兼容未闭合截断）
  const tagRegex = new RegExp(
    `<(?:${THINKING_TAGS})(?:\\s+[^>]*)?>([\\s\\S]*?)(?:<\\/(?:${THINKING_TAGS})>|$)`,
    'gi'
  );

  text = text.replace(tagRegex, (_, innerText) => {
    if (innerText && innerText.trim()) {
      collectedThoughts.push(innerText.trim());
    }
    return '';
  });

  // 2. 匹配 Markdown 代码块风格思维链 (```thought ... ```)
  const codeBlockRegex = new RegExp(
    `\`\`\`(?:${THINKING_TAGS})[\\r\\n]+([\\s\\S]*?)\`\`\``,
    'gi'
  );

  text = text.replace(codeBlockRegex, (_, innerText) => {
    if (innerText && innerText.trim()) {
      collectedThoughts.push(innerText.trim());
    }
    return '';
  });

  const thinking = collectedThoughts.join('\n\n---\n\n').trim();
  const conclusion = text.trim();

  return {
    thinking,
    // 若去除思考后正文为空（极端情况下模型将所有结论写进了思考标签），以思考内容兜底展示
    conclusion: conclusion || thinking,
    hasThinking: Boolean(thinking),
  };
}

export interface AIReasoningViewerProps {
  /** 原始结论文本（可能含有 <think> 等标签） */
  content?: string;
  /** 视觉主题：dark 适配数据大屏深色赛博风，light 适配管理端明亮风 */
  theme?: 'dark' | 'light';
  /** 是否默认展开思维链 */
  defaultExpanded?: boolean;
  /** 自定义外层样式 */
  style?: React.CSSProperties;
  /** 结论前缀标签（例如“结论描述: ”） */
  prefixLabel?: React.ReactNode;
}

export const AIReasoningViewer: React.FC<AIReasoningViewerProps> = ({
  content = '',
  theme = 'dark',
  defaultExpanded = false,
  style,
  prefixLabel,
}) => {
  const [isExpanded, setIsExpanded] = useState<boolean>(defaultExpanded);

  const { thinking, conclusion, hasThinking } = parseAIReasoningText(content);
  const isDark = theme === 'dark';

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 8, width: '100%', ...style }}>
      {/* 1. 若提取到思维链，渲染专业现代的折叠推演面板 */}
      {hasThinking && (
        <div
          style={{
            background: isDark ? 'rgba(0, 240, 255, 0.04)' : '#f6f8fa',
            border: isDark ? '1px solid rgba(0, 240, 255, 0.22)' : '1px solid #d0d7de',
            borderRadius: 6,
            overflow: 'hidden',
            transition: 'all 0.2s ease',
          }}
        >
          {/* 折叠触发栏 */}
          <div
            onClick={() => setIsExpanded(!isExpanded)}
            style={{
              padding: '6px 12px',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
              cursor: 'pointer',
              userSelect: 'none',
              background: isDark
                ? isExpanded
                  ? 'rgba(0, 240, 255, 0.08)'
                  : 'rgba(0, 240, 255, 0.03)'
                : isExpanded
                ? '#eaeef2'
                : 'transparent',
              borderBottom: isExpanded
                ? isDark
                  ? '1px dashed rgba(0, 240, 255, 0.18)'
                  : '1px dashed #d0d7de'
                : 'none',
            }}
          >
            <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
              <BulbOutlined style={{ color: isDark ? '#00f0ff' : '#0969da', fontSize: 13 }} />
              <span
                style={{
                  fontSize: 12,
                  fontWeight: 600,
                  color: isDark ? '#00f0ff' : '#1f2328',
                  letterSpacing: 0.3,
                }}
              >
                AI 深度推理思维链 (Reasoning CoT)
              </span>
              <Tag
                style={{
                  fontSize: 10,
                  padding: '0 6px',
                  borderRadius: 10,
                  margin: 0,
                  background: isDark ? 'rgba(0, 240, 255, 0.12)' : 'rgba(9, 105, 218, 0.08)',
                  borderColor: isDark ? 'rgba(0, 240, 255, 0.3)' : 'rgba(9, 105, 218, 0.2)',
                  color: isDark ? '#70e6ff' : '#0969da',
                }}
              >
                {thinking.length} 字符推演
              </Tag>
            </div>

            <div style={{ display: 'flex', alignItems: 'center', gap: 6, fontSize: 11, color: isDark ? 'rgba(255, 255, 255, 0.5)' : '#656d76' }}>
              <span>{isExpanded ? '收起思考' : '展开推导'}</span>
              {isExpanded ? <UpOutlined style={{ fontSize: 10 }} /> : <DownOutlined style={{ fontSize: 10 }} />}
            </div>
          </div>

          {/* 展开的思维链细节 */}
          {isExpanded && (
            <div
              style={{
                padding: '10px 14px',
                maxHeight: 220,
                overflowY: 'auto',
                fontSize: 11.5,
                lineHeight: 1.6,
                fontFamily: 'SFMono-Regular, Consolas, "Liberation Mono", Menlo, monospace',
                whiteSpace: 'pre-wrap',
                wordBreak: 'break-word',
                color: isDark ? 'rgba(220, 240, 255, 0.75)' : '#57606a',
                background: isDark ? 'rgba(4, 10, 22, 0.75)' : '#ffffff',
              }}
            >
              {thinking}
            </div>
          )}
        </div>
      )}

      {/* 2. 正式结论（纯净展示） */}
      <div style={{ lineHeight: 1.6 }}>
        {prefixLabel && (
          <span
            style={{
              color: isDark ? 'rgba(255, 255, 255, 0.5)' : 'var(--text-secondary, #656d76)',
              marginRight: 4,
            }}
          >
            {prefixLabel}
          </span>
        )}
        <span
          style={{
            color: isDark ? '#ffffff' : 'var(--text-primary, #1f2328)',
            whiteSpace: 'pre-wrap',
            wordBreak: 'break-word',
          }}
        >
          {conclusion}
        </span>
      </div>
    </div>
  );
};
