import { StackActions } from '@react-navigation/native';

import type { UserEvent } from '@api/mappers/events';
import { fetchSharedPlan, SharedPlanResolution } from '@api/sharedPlan';
import {
  getSharedPlanSnapshot,
  hasPendingPlanLink,
  openPlanLink,
  PlanLinkNavigator,
  queuePlanLink,
  queuePlanLinkUrl,
  resetPlanLinksForTests,
  subscribePendingPlanLink,
  takePendingPlanLink,
} from '@navigation/planLinks';
import { trackEvent } from '@services/analytics';
import { logger } from '@services/logger';

jest.mock('@api/sharedPlan', () => ({ fetchSharedPlan: jest.fn() }));
jest.mock('@services/analytics', () => ({ trackEvent: jest.fn(() => Promise.resolve()) }));
jest.mock('@services/logger', () => ({
  logger: { warn: jest.fn(), error: jest.fn(), log: jest.fn() },
}));

const mockFetchSharedPlan = fetchSharedPlan as jest.MockedFunction<typeof fetchSharedPlan>;
const event = { id: '42', title: 'Sunday walk and talk', ownerId: 9 } as UserEvent;

const createNavigator = (ready = true) =>
  ({
    isReady: jest.fn(() => ready),
    navigate: jest.fn(),
    dispatch: jest.fn(),
  }) as unknown as PlanLinkNavigator & {
    navigate: jest.Mock;
    dispatch: jest.Mock;
  };

const openQueued = async (navigator: PlanLinkNavigator) => {
  const link = takePendingPlanLink();
  if (!link) throw new Error('no pending link');
  return openPlanLink(link, navigator);
};

beforeEach(() => {
  jest.clearAllMocks();
  resetPlanLinksForTests();
});

it('opens a live plan on Event Details with the join sheet raised', async () => {
  mockFetchSharedPlan.mockResolvedValue({ state: 'live', code: 'x7Kq2m', event });
  const navigator = createNavigator();

  expect(queuePlanLinkUrl('https://weifapp.com/p/x7Kq2m/sunday-walk')).toBe(true);
  await openQueued(navigator);

  expect(mockFetchSharedPlan).toHaveBeenCalledWith('x7Kq2m');
  expect(navigator.dispatch).toHaveBeenCalledWith(
    StackActions.push('EventDetails', {
      eventId: '42',
      origin: 'Events',
      shareCode: 'x7Kq2m',
      openJoinSheet: true,
    }),
  );
  expect(navigator.navigate).not.toHaveBeenCalled();
  expect(getSharedPlanSnapshot('42')).toBe(event);
  expect(trackEvent).toHaveBeenCalledWith('plan_link_open', { via: 'link', state: 'live' });
});

it.each<[SharedPlanResolution['state'], SharedPlanResolution]>([
  ['ended', { state: 'ended', code: 'x7Kq2m', event }],
  ['unavailable', { state: 'unavailable', code: 'x7Kq2m' }],
])('lands an %s plan on Discover with the unavailable notice', async (state, result) => {
  mockFetchSharedPlan.mockResolvedValue(result);
  const navigator = createNavigator();

  queuePlanLink({ code: 'x7Kq2m', via: 'install_referrer' });
  await openQueued(navigator);

  expect(navigator.navigate).toHaveBeenCalledWith('Main', {
    screen: 'Events',
    params: { notificationNotice: 'unavailable' },
  });
  expect(navigator.dispatch).not.toHaveBeenCalled();
  expect(trackEvent).toHaveBeenCalledWith('plan_link_open', { via: 'install_referrer', state });
});

it('opens Discover quietly when the share code cannot be resolved', async () => {
  mockFetchSharedPlan.mockRejectedValue(new Error('Network request failed'));
  const navigator = createNavigator();

  queuePlanLink({ code: 'x7Kq2m', via: 'link' });
  await expect(openQueued(navigator)).resolves.toEqual({ state: 'error', code: 'x7Kq2m' });

  expect(navigator.navigate).toHaveBeenCalledWith('Main', { screen: 'Events' });
  expect(logger.warn).toHaveBeenCalled();
  expect(trackEvent).not.toHaveBeenCalled();
});

it('does not count a plan reopened after onboarding as a new link open', async () => {
  mockFetchSharedPlan.mockResolvedValue({ state: 'live', code: 'x7Kq2m', event });

  queuePlanLink({ code: 'x7Kq2m', via: 'link', track: false });
  await openQueued(createNavigator());

  expect(trackEvent).not.toHaveBeenCalled();
});

it('ignores URLs that are not plan links', () => {
  expect(queuePlanLinkUrl('https://weifapp.com/privacy')).toBe(false);
  expect(queuePlanLinkUrl(null)).toBe(false);
  expect(hasPendingPlanLink()).toBe(false);
  expect(mockFetchSharedPlan).not.toHaveBeenCalled();
});

it('keeps only the latest link and notifies subscribers', () => {
  mockFetchSharedPlan.mockResolvedValue({ state: 'unavailable', code: 'any' });
  const listener = jest.fn();
  const unsubscribe = subscribePendingPlanLink(listener);

  queuePlanLink({ code: 'first111', via: 'link' });
  queuePlanLink({ code: 'second22', via: 'link' });
  unsubscribe();
  queuePlanLink({ code: 'third333', via: 'link' });

  expect(listener).toHaveBeenCalledTimes(2);
  expect(takePendingPlanLink()?.code).toBe('third333');
  expect(takePendingPlanLink()).toBeNull();
});

it('does not navigate before the container is ready', async () => {
  mockFetchSharedPlan.mockResolvedValue({ state: 'live', code: 'x7Kq2m', event });
  const navigator = createNavigator(false);

  queuePlanLink({ code: 'x7Kq2m', via: 'link' });
  await openQueued(navigator);

  expect(navigator.dispatch).not.toHaveBeenCalled();
  expect(navigator.navigate).not.toHaveBeenCalled();
});
