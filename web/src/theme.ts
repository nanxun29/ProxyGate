import { useSyncExternalStore } from 'react';

export type ThemeMode = 'light' | 'dark';

const STORAGE_KEY = 'pg-theme';

function readInitial(): ThemeMode {
  if (typeof window === 'undefined') return 'light';
  const saved = window.localStorage.getItem(STORAGE_KEY);
  if (saved === 'dark' || saved === 'light') return saved;
  return window.matchMedia?.('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
}

let mode: ThemeMode = readInitial();
const listeners = new Set<() => void>();

function apply(m: ThemeMode) {
  if (typeof document === 'undefined') return;
  document.documentElement.dataset.theme = m;
  document.documentElement.style.colorScheme = m;
  document.body.style.background = m === 'dark' ? '#000' : '#f5f5f5';
}

apply(mode);

export function getThemeMode(): ThemeMode {
  return mode;
}

export function setThemeMode(next: ThemeMode) {
  mode = next;
  if (typeof window !== 'undefined') {
    window.localStorage.setItem(STORAGE_KEY, next);
  }
  apply(next);
  listeners.forEach((fn) => fn());
}

export function toggleThemeMode() {
  setThemeMode(mode === 'dark' ? 'light' : 'dark');
}

function subscribe(fn: () => void) {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

export function useThemeMode(): ThemeMode {
  return useSyncExternalStore(
    subscribe,
    () => mode,
    () => 'light' as ThemeMode,
  );
}
