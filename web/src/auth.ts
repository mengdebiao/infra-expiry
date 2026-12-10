import { ref, shallowRef } from 'vue';
import { api } from './api.ts';
import { readableError } from './state.ts';
import type { Session } from './types.ts';

export const session = shallowRef<Session | null>(null);
export const sessionReady = ref(false);
export const startupError = ref('');
let restoration: Promise<void> | undefined;

export function ensureSession(): Promise<void> {
  if (sessionReady.value) return Promise.resolve();
  if (!restoration) {
    startupError.value = '';
    restoration = api.restore()
      .then(value => {
        session.value = value;
        sessionReady.value = true;
      })
      .catch(error => { startupError.value = readableError(error); })
      .finally(() => { restoration = undefined; });
  }
  return restoration;
}
