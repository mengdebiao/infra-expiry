import { onScopeDispose, shallowRef } from 'vue';

export type ThemeMode = 'light' | 'dark' | 'auto';
interface ThemeState { mode: ThemeMode; resolved: 'light' | 'dark' }
declare global {
  interface Window {
    infraExpiryTheme: {
      getState(): ThemeState;
      setMode(value: ThemeMode): void;
      subscribe(listener: (state: ThemeState) => void): () => void;
    };
  }
}

export function useTheme() {
  const state = shallowRef(window.infraExpiryTheme.getState());
  const unsubscribe = window.infraExpiryTheme.subscribe(value => { state.value = value; });
  onScopeDispose(unsubscribe);
  return { state, setMode: (mode: ThemeMode) => window.infraExpiryTheme.setMode(mode) };
}
