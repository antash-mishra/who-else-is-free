import { useCallback, useEffect, useMemo, useRef } from 'react';

import type { FlatList, NativeScrollEvent, NativeSyntheticEvent, ScrollView } from 'react-native';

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
  // FlatList's own `scrollToEnd` estimates rows it has not measured and leaves out
  // the content's bottom padding, so it stops short; the native one does not.
  const scrollToLatest = useCallback((animated: boolean) => {
    // React Native types this as an element; it returns the ScrollView's methods.
    const scrollView = listRef.current?.getScrollResponder() as unknown as
      | Pick<ScrollView, 'scrollToEnd'>
      | null
      | undefined;
    scrollView?.scrollToEnd({ animated });
  }, []);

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
      scrollToLatest(!isOpening.current);
    }, NEW_MESSAGE_SCROLL_DELAY_MS);
    return () => clearTimeout(timer);
  }, [conversationId, messageCount, scrollToLatest]);

  const onContentSizeChange = useCallback(() => {
    if (isFollowing.current) scrollToLatest(!isOpening.current);
    if (settleTimer.current) clearTimeout(settleTimer.current);
    settleTimer.current = setTimeout(() => {
      isOpening.current = false;
    }, OPENING_SETTLE_MS);
  }, [scrollToLatest]);

  // The list can get shorter once the header and composer have their final size.
  const onLayout = useCallback(() => {
    if (isOpening.current && isFollowing.current) scrollToLatest(false);
  }, [scrollToLatest]);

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
      onLayout,
      onScrollBeginDrag,
      onScrollEndDrag: onScrollStop,
      onMomentumScrollEnd: onScrollStop,
    }),
    [onContentSizeChange, onLayout, onScrollBeginDrag, onScrollStop],
  );

  return { listRef, listProps, scrollToLatest };
};
