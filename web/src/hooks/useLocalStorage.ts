import { useState, useCallback } from 'react';

/**
 * 与 localStorage 同步的 useState
 * - 初始值从 localStorage 读取，读取失败时降级到 defaultValue
 * - 每次 setState 同步写入 localStorage
 */
export function useLocalStorage<T>(key: string, defaultValue: T) {
  const [value, setValueState] = useState<T>(() => {
    try {
      const raw = localStorage.getItem(key);
      if (raw === null) return defaultValue;
      return JSON.parse(raw) as T;
    } catch {
      return defaultValue;
    }
  });

  const setValue = useCallback(
    (next: T | ((prev: T) => T)) => {
      setValueState((prev) => {
        const resolved = typeof next === 'function' ? (next as (p: T) => T)(prev) : next;
        try {
          localStorage.setItem(key, JSON.stringify(resolved));
        } catch {
          // 存储满或隐私模式下忽略
        }
        return resolved;
      });
    },
    [key],
  );

  return [value, setValue] as const;
}
