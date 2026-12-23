import type { PushData } from '@context/pushRouting';

/**
 * The tapped push notification still waiting to open. A tap can arrive while
 * the splash is up, and the splash ends by resetting the stack to Main, which
 * would throw away any screen opened before it. Taps are kept here and opened
 * by `usePendingPushOpener` once Main is mounted and the launch bloom has faded.
 */

type Listener = () => void;

let pendingPush: PushData | null = null;
let openingCount = 0;
let lastMessageId: string | undefined;
const listeners = new Set<Listener>();

/**
 * Queues a tapped push; the latest tap wins. Firebase can deliver one tap
 * twice (as the opened event and as the launch notification, which Android
 * also repeats to a rebuilt activity), so a repeated `messageId` is ignored.
 * Returns false for a repeat.
 */
export const queuePush = (data: PushData, messageId?: string): boolean => {
  if (messageId) {
    if (messageId === lastMessageId) return false;
    lastMessageId = messageId;
  }
  pendingPush = data;
  listeners.forEach((listener) => listener());
  return true;
};

export const peekPendingPush = (): PushData | null => pendingPush;

export const takePendingPush = (): PushData | null => {
  const push = pendingPush;
  pendingPush = null;
  return push;
};

/** Counts the tap as unsettled until `opening` finishes. */
export const trackPushOpening = async <T>(opening: Promise<T>): Promise<T> => {
  openingCount += 1;
  try {
    return await opening;
  } finally {
    openingCount -= 1;
  }
};

/** True while a tap is waiting or being resolved, so nothing else should cover the screen. */
export const isPushTapUnsettled = () => pendingPush != null || openingCount > 0;

export const subscribePendingPush = (listener: Listener) => {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
};

/** Test-only reset of module state. */
export const resetPendingPushForTests = () => {
  pendingPush = null;
  openingCount = 0;
  lastMessageId = undefined;
  listeners.clear();
};
