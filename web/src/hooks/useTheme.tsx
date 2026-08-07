import { useState, useEffect, useCallback, createContext, useContext } from 'react';

type ThemeMode = 'light' | 'dark';
type UserPreference = ThemeMode | 'system';

const STORAGE_KEY = 'ndtw-theme-preference';

function getSystemTheme(): ThemeMode {
  return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
}

function getStoredPreference(): UserPreference {
  try {
    const stored = localStorage.getItem(STORAGE_KEY);
    if (stored === 'light' || stored === 'dark' || stored === 'system') {
      return stored;
    }
  } catch {
    // localStorage 不可用时忽略
  }
  return 'system';
}

function resolveTheme(preference: UserPreference): ThemeMode {
  return preference === 'system' ? getSystemTheme() : preference;
}

interface ThemeContextValue {
  resolvedMode: ThemeMode;
  userPreference: UserPreference;
  setUserPreference: (pref: UserPreference) => void;
  toggleTheme: () => void;
}

const ThemeContext = createContext<ThemeContextValue | null>(null);

export function ThemeProvider({ children }: { children: React.ReactNode }) {
  const [userPreference, setUserPreferenceState] = useState<UserPreference>(getStoredPreference);
  const [resolvedMode, setResolvedMode] = useState<ThemeMode>(() => resolveTheme(getStoredPreference()));

  // 监听系统主题变化
  useEffect(() => {
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    const handler = () => {
      if (userPreference === 'system') {
        setResolvedMode(getSystemTheme());
      }
    };
    mq.addEventListener('change', handler);
    return () => mq.removeEventListener('change', handler);
  }, [userPreference]);

  const setUserPreference = useCallback((pref: UserPreference) => {
    setUserPreferenceState(pref);
    try {
      localStorage.setItem(STORAGE_KEY, pref);
    } catch {
      // ignore
    }
    setResolvedMode(resolveTheme(pref));
  }, []);

  const toggleTheme = useCallback(() => {
    setResolvedMode((prev) => {
      const next: ThemeMode = prev === 'dark' ? 'light' : 'dark';
      try {
        localStorage.setItem(STORAGE_KEY, next);
      } catch {
        // ignore
      }
      setUserPreferenceState(next);
      return next;
    });
  }, []);

  return (
    <ThemeContext.Provider value={{ resolvedMode, userPreference, setUserPreference, toggleTheme }}>
      {children}
    </ThemeContext.Provider>
  );
}

export function useTheme(): ThemeContextValue {
  const ctx = useContext(ThemeContext);
  if (!ctx) {
    throw new Error('useTheme must be used within a ThemeProvider');
  }
  return ctx;
}
