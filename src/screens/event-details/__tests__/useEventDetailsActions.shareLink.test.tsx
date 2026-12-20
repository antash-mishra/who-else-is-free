/**
 * Plan links: Event Details opened from a shared link raises the join sheet
 * (unless there is nothing to ask for) and its join request carries
 * `source: 'share'`, including the request queued behind sign-in.
 */
import { InteractionManager } from 'react-native';

import { act, renderHook } from '@testing-library/react-native';

import { UserEvent } from '@context/EventsContext';

import { useEventDetailsActions } from '../useEventDetailsActions';

type MockAuth = { user: { id: number } | null; token: string | null; authFetch: jest.Mock };

const mockAuthFetch = jest.fn();
const mockQueuePlanLink = jest.fn();
let mockAuth: MockAuth = { user: null, token: null, authFetch: mockAuthFetch };

jest.mock('@context/AuthContext', () => ({ useAuth: () => mockAuth }));
jest.mock('@context/ChatContext', () => ({
  useChat: () => ({
    setActiveConversation: jest.fn(),
    refreshConversations: jest.fn(() => Promise.resolve()),
  }),
}));
jest.mock('@context/EventsContext', () => ({
  useEvents: () => ({
    markEventRequested: jest.fn(),
    unmarkEventRequested: jest.fn(),
  }),
}));
jest.mock('@navigation/planLinks', () => ({
  queuePlanLink: (...args: unknown[]) => mockQueuePlanLink(...args),
}));

const event = { id: '591', ownerId: 55, title: 'Test plan', groupType: 'Group' } as UserEvent;
const navigation = { reset: jest.fn() };

const baseProps = {
  navigation: navigation as unknown as Parameters<typeof useEventDetailsActions>[0]['navigation'],
  origin: 'Events',
  event,
  eventAnalyticsParams: {},
  eventNumericId: 591,
  requestStoreKey: null,
  eventConversation: null,
  isOwner: false,
  isSingleEvent: false,
  isConversationMember: false,
  hasPendingRequest: false,
  setHasPendingRequest: jest.fn(),
  setUserIntroMessage: jest.fn(),
  setDisableHostRequestPolling: jest.fn(),
};

const shareProps = { ...baseProps, shareCode: 'x7Kq2m', openJoinSheet: true };

const created = { status: 201, ok: true, json: () => Promise.resolve({}) };

let pendingTasks: (() => void)[] = [];

beforeEach(() => {
  jest.clearAllMocks();
  mockAuth = { user: null, token: null, authFetch: mockAuthFetch };
  pendingTasks = [];
  jest.spyOn(InteractionManager, 'runAfterInteractions').mockImplementation((task) => {
    pendingTasks.push(task as () => void);
    return { then: jest.fn(), done: jest.fn(), cancel: jest.fn() } as unknown as ReturnType<
      typeof InteractionManager.runAfterInteractions
    >;
  });
});

afterEach(() => {
  jest.restoreAllMocks();
});

const flushInteractions = () => {
  act(() => {
    pendingTasks.splice(0).forEach((task) => task());
  });
};

const sentBody = () => JSON.parse(mockAuthFetch.mock.calls[0][1].body as string);

test('raises the join sheet once the screen settles', () => {
  const { result } = renderHook(() => useEventDetailsActions(shareProps));
  expect(result.current.shouldShowInvitePrompt).toBe(false);

  flushInteractions();

  expect(result.current.shouldShowInvitePrompt).toBe(true);
});

test.each([
  ['the host', { isOwner: true }],
  ['a member', { isConversationMember: true }],
  ['someone who already asked', { hasPendingRequest: true }],
])('does not raise the join sheet for %s', (_label, overrides) => {
  const { result } = renderHook(() => useEventDetailsActions({ ...shareProps, ...overrides }));

  flushInteractions();

  expect(result.current.shouldShowInvitePrompt).toBe(false);
});

test('rechecks membership when the transition settles', () => {
  const { result, rerender } = renderHook(
    (props: typeof shareProps & { isConversationMember?: boolean }) =>
      useEventDetailsActions(props),
    { initialProps: shareProps },
  );
  rerender({ ...shareProps, isConversationMember: true });

  flushInteractions();

  expect(result.current.shouldShowInvitePrompt).toBe(false);
});

test('plans opened normally do not raise the sheet or send a source', async () => {
  mockAuth = { user: { id: 77 }, token: 'token', authFetch: mockAuthFetch };
  mockAuthFetch.mockResolvedValue(created);
  const { result } = renderHook(() => useEventDetailsActions(baseProps));

  flushInteractions();
  expect(result.current.shouldShowInvitePrompt).toBe(false);

  act(() => result.current.setInviteMessage('Hi!'));
  await act(async () => {
    await result.current.handleSendInvite();
  });
  expect(sentBody()).toEqual({ message: 'Hi!' });
});

test('a signed-in request from a plan link sends source share', async () => {
  mockAuth = { user: { id: 77 }, token: 'token', authFetch: mockAuthFetch };
  mockAuthFetch.mockResolvedValue(created);
  const { result } = renderHook(() => useEventDetailsActions(shareProps));
  flushInteractions();

  act(() => result.current.setInviteMessage('Hi!'));
  await act(async () => {
    await result.current.handleSendInvite();
  });

  expect(sentBody()).toEqual({ message: 'Hi!', source: 'share' });
});

test('the request queued behind sign-in keeps source share', async () => {
  mockAuthFetch.mockResolvedValue(created);
  const hook = renderHook((props: typeof shareProps) => useEventDetailsActions(props), {
    initialProps: shareProps,
  });
  flushInteractions();
  act(() => hook.result.current.setInviteMessage('Hi, can I join?'));
  await act(async () => {
    await hook.result.current.handleSendInvite();
  });
  expect(hook.result.current.signInVisible).toBe(true);
  expect(mockAuthFetch).not.toHaveBeenCalled();

  mockAuth = { user: { id: 77 }, token: 'guest-token', authFetch: mockAuthFetch };
  await act(async () => {
    hook.rerender({ ...shareProps });
  });

  expect(mockAuthFetch).toHaveBeenCalledTimes(1);
  expect(sentBody()).toEqual({ message: 'Hi, can I join?', source: 'share' });
});

test('a new account reopens the shared plan after onboarding', () => {
  const { result } = renderHook(() => useEventDetailsActions(shareProps));

  result.current.handleSignInSuccess(false);

  expect(mockQueuePlanLink).toHaveBeenCalledWith({ code: 'x7Kq2m', via: 'link', track: false });
  expect(navigation.reset).toHaveBeenCalledWith({ index: 0, routes: [{ name: 'Onboarding' }] });
});

test('a plan opened normally does not requeue after onboarding', () => {
  const { result } = renderHook(() => useEventDetailsActions(baseProps));

  result.current.handleSignInSuccess(false);

  expect(mockQueuePlanLink).not.toHaveBeenCalled();
});

test('re-raises the join sheet when a share link re-targets an already-mounted EventDetails', () => {
  const hook = renderHook(
    (props: typeof shareProps & { openJoinSheetKey?: number }) => useEventDetailsActions(props),
    { initialProps: { ...shareProps, openJoinSheetKey: 1 } },
  );
  flushInteractions();
  expect(hook.result.current.shouldShowInvitePrompt).toBe(true);

  act(() => hook.result.current.setShowInvitePrompt(false));
  expect(hook.result.current.shouldShowInvitePrompt).toBe(false);

  // Same key does not reopen after dismissal.
  hook.rerender({ ...shareProps, openJoinSheetKey: 1 });
  flushInteractions();
  expect(hook.result.current.shouldShowInvitePrompt).toBe(false);

  // Fresh openJoinSheetKey from tapping the share link again raises the sheet.
  hook.rerender({ ...shareProps, openJoinSheetKey: 2 });
  flushInteractions();
  expect(hook.result.current.shouldShowInvitePrompt).toBe(true);
});
