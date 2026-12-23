import { useCallback, useEffect, useMemo, useRef } from 'react';

import type { FlatList, NativeScrollEvent, NativeSyntheticEvent } from 'react-native';

import type { ChatMessage } from '@context/ChatContext';

const NEW_MESSAGE_SCROLL_DELAY_MS = 50;
/** A chat counts as open once its list has stopped growing for this long. */
const OPENING_SETTLE_MS = 500;
/** Within this distance of the end, someone is still following the latest message. */
const NEAR_END_PX = 80;

type Options = { conversationId: number | null; messageCount: number };

/**
 * Keeps a chat's list at its latest message. The list can appear after the
 * messages have loaded (a chat opened from a notification) and draws a long
 * chat a few rows at a time, so one scroll on load lands short or finds no list.
 * Follow the content size instead, until the person scrolls up to read.
 */
export const useFollowLatestMessage = ({ conversationId, messageCount }: Options) => {
  const listRef = useRef<FlatList<ChatMessage>>(null);
  const isFollowing = useRef(true);
  const isOpening = useRef(true);
  const settleTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const previous = useRef({ conversationId, messageCount });

  useEffect(
    () => () => {
      if (settleTimer.current) clearTimeout(settleTimer.current);
    },
    [],
  );

  useEffect(() => {
    const before = previous.current;
    previous.current = { conversationId, messageCount };
    if (before.conversationId !== conversationId || before.messageCount === 0) {
      isOpening.current = true;
    }
    if (messageCount === 0) return undefined;
    isFollowing.current = true;
    const timer = setTimeout(() => {
      listRef.current?.scrollToEnd({ animated: !isOpening.current });
    }, NEW_MESSAGE_SCROLL_DELAY_MS);
    return () => clearTimeout(timer);
  }, [conversationId, messageCount]);

  const onContentSizeChange = useCallback(() => {
    if (isFollowing.current) {
      listRef.current?.scrollToEnd({ animated: !isOpening.current });
    }
    if (settleTimer.current) clearTimeout(settleTimer.current);
    settleTimer.current = setTimeout(() => {
      isOpening.current = false;
    }, OPENING_SETTLE_MS);
  }, []);

  const onScrollBeginDrag = useCallback(() => {
    isFollowing.current = false;
  }, []);

  const onScrollStop = useCallback(({ nativeEvent }: NativeSyntheticEvent<NativeScrollEvent>) => {
    const { contentOffset, contentSize, layoutMeasurement } = nativeEvent;
    const toEnd = contentSize.height - layoutMeasurement.height - contentOffset.y;
    if (toEnd <= NEAR_END_PX) isFollowing.current = true;
  }, []);

  const listProps = useMemo(
    () => ({
      onContentSizeChange,
      onScrollBeginDrag,
      onScrollEndDrag: onScrollStop,
      onMomentumScrollEnd: onScrollStop,
    }),
    [onContentSizeChange, onScrollBeginDrag, onScrollStop],
  );

  return { listRef, listProps };
};
