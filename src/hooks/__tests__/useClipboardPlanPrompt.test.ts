import { act, renderHook } from '@testing-library/react-native';

import { useClipboardPlanPrompt } from '@hooks/useClipboardPlanPrompt';
import {
  queuePlanLink,
  resetPlanLinksForTests,
  routePlanLinkResult,
  setLaunchPlanLinkCapture,
  takePendingPlanLink,
} from '@navigation/planLinks';
import { trackEvent } from '@services/analytics';
import { consumeClipboardPlanCheck } from '@services/clipboardPlanHandoff';

jest.mock('@services/clipboardPlanHandoff', () => ({
  consumeClipboardPlanCheck: jest.fn(),
}));
jest.mock('@api/sharedPlan', () => ({
  fetchSharedPlan: jest.fn(() => Promise.resolve({ state: 'unavailable', code: 'x' })),
}));
jest.mock('@services/analytics', () => ({
  trackEvent: jest.fn(() => Promise.resolve()),
}));

const mockCheck = consumeClipboardPlanCheck as jest.Mock;

const openSheet = async () => {
  const hook = renderHook(() => useClipboardPlanPrompt());
  let offered: Promise<boolean> = Promise.resolve(false);
  await act(async () => {
    offered = hook.result.current.offer();
    await Promise.resolve();
    await Promise.resolve();
  });
  return { ...hook, offered };
};

beforeEach(() => {
  jest.clearAllMocks();
  resetPlanLinksForTests();
  mockCheck.mockResolvedValue(true);
});

it('shows no sheet when the clipboard check does not pass', async () => {
  mockCheck.mockResolvedValue(false);
  const { result } = renderHook(() => useClipboardPlanPrompt());

  let opened: boolean | undefined;
  await act(async () => {
    opened = await result.current.offer();
  });

  expect(opened).toBe(false);
  expect(result.current.sheetProps.visible).toBe(false);
});

it('tells the check to skip when a plan link already arrived this launch', async () => {
  queuePlanLink({ code: 'x7Kq2m', via: 'link' });
  mockCheck.mockResolvedValue(false);
  const { result } = renderHook(() => useClipboardPlanPrompt());

  await act(async () => {
    await result.current.offer();
  });

  expect(mockCheck).toHaveBeenCalledWith({ skip: true });
});

it('waits for the launch link capture before deciding', async () => {
  mockCheck.mockResolvedValue(false);
  let finishCapture: () => void = () => undefined;
  setLaunchPlanLinkCapture(
    new Promise<void>((resolve) => {
      finishCapture = resolve;
    }),
  );
  const { result } = renderHook(() => useClipboardPlanPrompt());

  let offered: Promise<boolean> = Promise.resolve(false);
  await act(async () => {
    offered = result.current.offer();
    await Promise.resolve();
  });
  expect(mockCheck).not.toHaveBeenCalled();

  await act(async () => {
    queuePlanLink({ code: 'x7Kq2m', via: 'link' });
    finishCapture();
  });
  await expect(offered).resolves.toBe(false);
  expect(mockCheck).toHaveBeenCalledWith({ skip: true });
});

it('routes a pasted plan link through the pending link store with via clipboard', async () => {
  const { result, offered } = await openSheet();
  expect(result.current.sheetProps.visible).toBe(true);

  act(() => {
    result.current.sheetProps.onPaste({
      type: 'text',
      text: 'https://weifapp.com/p/x7Kq2m/friday-hike',
    });
  });
  expect(result.current.sheetProps.visible).toBe(false);
  // Nothing opens until the sheet has left the screen.
  expect(takePendingPlanLink()).toBeNull();

  await act(async () => {
    result.current.sheetProps.onClosed();
  });

  await expect(offered).resolves.toBe(true);
  const link = takePendingPlanLink();
  expect(link).toMatchObject({ code: 'x7Kq2m', via: 'clipboard', track: true });

  routePlanLinkResult(
    link!,
    { state: 'unavailable', code: 'x7Kq2m' },
    { isReady: () => false, navigate: jest.fn(), dispatch: jest.fn() },
  );
  expect(trackEvent).toHaveBeenCalledWith('plan_link_open', {
    via: 'clipboard',
    state: 'unavailable',
  });
});

it('closes silently when the pasted text is not a plan link', async () => {
  const { result, offered } = await openSheet();

  act(() => {
    result.current.sheetProps.onPaste({ type: 'text', text: 'https://example.com/p/x7Kq2m' });
  });
  await act(async () => {
    result.current.sheetProps.onClosed();
  });

  await expect(offered).resolves.toBe(false);
  expect(takePendingPlanLink()).toBeNull();
});

it('ignores a second paste report and Not now after answering', async () => {
  const { result, offered } = await openSheet();

  act(() => {
    result.current.sheetProps.onPaste({ type: 'text', text: 'not a link' });
    result.current.sheetProps.onPaste({ type: 'text', text: 'https://weifapp.com/p/x7Kq2m' });
    result.current.sheetProps.onDismiss();
  });
  await act(async () => {
    result.current.sheetProps.onClosed();
  });

  await expect(offered).resolves.toBe(false);
  expect(takePendingPlanLink()).toBeNull();
});

it('Not now closes without opening anything', async () => {
  const { result, offered } = await openSheet();

  act(() => {
    result.current.sheetProps.onDismiss();
  });
  await act(async () => {
    result.current.sheetProps.onClosed();
  });

  await expect(offered).resolves.toBe(false);
  expect(takePendingPlanLink()).toBeNull();
});
