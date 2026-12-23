import type { PushData } from '@context/pushRouting';

/**
 * The tapped push notification still waiting to open. A tap can arrive while
 * the splash is up, and the splash ends by resetting the stack to Main, which
 * would throw away any screen opened before it. Taps are kept here and opened
 * by `usePendingPushOpener` once Main is mounted and the launch bloom has faded.
 */

type Listener = () => void;

let pendingPush: PushData | null = null;
const listeners = new Set<Listener>();

/** Queues a tapped push; the latest tap wins. */
export const queuePush = (data: PushData) => {
  pendingPush = data;
  listeners.forEach((listener) => listener());
};

export const takePendingPush = (): PushData | null => {
  const push = pendingPush;
  pendingPush = null;
  return push;
};

export const subscribePendingPush = (listener: Listener) => {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
};

/** Test-only reset of module state. */
export const resetPendingPushForTests = () => {
  pendingPush = null;
  listeners.clear();
};
