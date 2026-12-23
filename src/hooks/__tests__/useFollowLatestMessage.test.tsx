import { act, renderHook } from '@testing-library/react-native';

import { useFollowLatestMessage } from '@hooks/useFollowLatestMessage';

type Props = { conversationId: number | null; messageCount: number };

const scrollToEnd = jest.fn();
const at = (offset: number, contentHeight = 2000) =>
  ({
    nativeEvent: {
      contentOffset: { x: 0, y: offset },
      contentSize: { width: 400, height: contentHeight },
      layoutMeasurement: { width: 400, height: 600 },
    },
  }) as never;

const setup = (props: Props, isListMounted = true) => {
  const view = renderHook((next: Props) => useFollowLatestMessage(next), { initialProps: props });
  const mountList = () => {
    view.result.current.listRef.current = {
      // The list's own version estimates unmeasured rows and skips the bottom padding.
      scrollToEnd: () => {
        throw new Error('stops short of the end');
      },
      getScrollResponder: () => ({ scrollToEnd }),
    } as never;
  };
  if (isListMounted) mountList();
  const grow = () => act(() => view.result.current.listProps.onContentSizeChange());
  return { ...view, mountList, grow, list: () => view.result.current.listProps };
};

describe('useFollowLatestMessage', () => {
  beforeEach(() => {
    jest.useFakeTimers();
    scrollToEnd.mockClear();
  });
  afterEach(() => jest.useRealTimers());

  it('reaches the end when the list appears after the messages have loaded', () => {
    const { mountList, grow } = setup({ conversationId: 9, messageCount: 20 }, false);
    act(() => jest.advanceTimersByTime(1000));
    mountList();
    grow();
    expect(scrollToEnd).toHaveBeenLastCalledWith({ animated: false });
  });

  it('stays at the end, without animating, while a long chat is still being drawn', () => {
    const { grow } = setup({ conversationId: 9, messageCount: 50 });
    grow();
    act(() => jest.advanceTimersByTime(300));
    scrollToEnd.mockClear();
    grow();
    act(() => jest.advanceTimersByTime(300));
    grow();
    expect(scrollToEnd.mock.calls).toEqual([[{ animated: false }], [{ animated: false }]]);
  });

  it('stays at the end when the list is resized while opening, not afterwards', () => {
    const { grow, list } = setup({ conversationId: 9, messageCount: 5 });
    grow();
    act(() => jest.advanceTimersByTime(100));
    scrollToEnd.mockClear();
    act(() => list().onLayout());
    expect(scrollToEnd.mock.calls).toEqual([[{ animated: false }]]);
    act(() => jest.advanceTimersByTime(1000));
    act(() => list().onLayout());
    expect(scrollToEnd).toHaveBeenCalledTimes(1);
  });

  it('leaves someone reading older messages where they are', () => {
    const { grow, list } = setup({ conversationId: 9, messageCount: 50 });
    grow();
    act(() => jest.advanceTimersByTime(1000));
    act(() => {
      list().onScrollBeginDrag();
      list().onScrollEndDrag(at(200));
    });
    scrollToEnd.mockClear();
    grow();
    expect(scrollToEnd).not.toHaveBeenCalled();

    act(() => list().onMomentumScrollEnd(at(1390)));
    grow();
    expect(scrollToEnd).toHaveBeenCalledTimes(1);
  });

  it('animates to a new message once the chat is open', () => {
    const { grow, rerender } = setup({ conversationId: 9, messageCount: 5 });
    grow();
    act(() => jest.advanceTimersByTime(1000));
    scrollToEnd.mockClear();
    rerender({ conversationId: 9, messageCount: 6 });
    act(() => jest.advanceTimersByTime(50));
    expect(scrollToEnd.mock.calls).toEqual([[{ animated: true }]]);
  });

  it('starts at the end again in another chat', () => {
    const { grow, list, rerender } = setup({ conversationId: 9, messageCount: 5 });
    grow();
    act(() => jest.advanceTimersByTime(1000));
    act(() => list().onScrollBeginDrag());
    rerender({ conversationId: 10, messageCount: 5 });
    scrollToEnd.mockClear();
    grow();
    expect(scrollToEnd).toHaveBeenLastCalledWith({ animated: false });
  });
});
