/**
 * "Plan created" toast on My Plans offers sharing the new plan.
 */

import React from 'react';

import { fireEvent, render, screen, waitFor } from '@testing-library/react-native';

import { mockConversations, mockEvents, mockUsers } from '../../__tests__/mocks/mockData';
import MyEventsScreen from '../MyEventsScreen';

const mockSharePlan = jest.fn();
const mockSetParams = jest.fn();
let mockRouteParams: Record<string, unknown> = {};

jest.mock('@react-navigation/native', () => {
  const actualNav = jest.requireActual('@react-navigation/native');
  return {
    ...actualNav,
    useNavigation: () => ({ navigate: jest.fn(), goBack: jest.fn(), setParams: mockSetParams }),
    useRoute: () => ({ key: 'MyEvents-test', name: 'MyEvents', params: mockRouteParams }),
    useIsFocused: () => true,
  };
});

jest.mock('@react-navigation/bottom-tabs', () => ({
  ...jest.requireActual('@react-navigation/bottom-tabs'),
  useBottomTabBarHeight: () => 0,
}));

const mockUseEvents = jest.fn();
jest.mock('@context/AuthContext', () => ({ useAuth: () => ({ user: mockUsers[0] }) }));
jest.mock('@context/EventsContext', () => ({ useEvents: () => mockUseEvents() }));
jest.mock('@context/ChatContext', () => ({
  useChat: () => ({ conversations: mockConversations }),
}));
jest.mock('@hooks/useSharePlan', () => ({
  useSharePlan: () => ({
    sharePlan: mockSharePlan,
    isSharing: false,
    shareError: null,
    clearShareError: jest.fn(),
  }),
}));
jest.mock('@components/ConfettiOverlay', () => () => null);
jest.mock('@components/EventActionBadge', () => {
  const { Pressable, Text, View } = require('react-native');
  return function MockEventActionBadge(props: {
    visible: boolean;
    label: string;
    detail?: string;
    action?: { label: string; onPress: () => void; testID?: string };
  }) {
    if (!props.visible) return null;
    return (
      <View testID="event-action-badge">
        <Text>{props.label}</Text>
        {props.action ? (
          <>
            <Text>{props.detail}</Text>
            <Pressable testID={props.action.testID} onPress={props.action.onPress}>
              <Text>{props.action.label}</Text>
            </Pressable>
          </>
        ) : null}
      </View>
    );
  };
});
jest.mock('react-native-safe-area-context', () => {
  const { View } = require('react-native');
  return {
    useSafeAreaInsets: () => ({ top: 0, bottom: 0, left: 0, right: 0 }),
    SafeAreaProvider: ({ children }: { children: React.ReactNode }) => children,
    SafeAreaView: ({ children }: { children: React.ReactNode }) => <View>{children}</View>,
  };
});

describe('MyEventsScreen plan created toast', () => {
  const hostedEvents = mockEvents.filter((event) => event.ownerId === mockUsers[0].id);
  const createdEvent = hostedEvents[0];

  beforeEach(() => {
    jest.clearAllMocks();
    mockUseEvents.mockReturnValue({
      events: mockEvents,
      userEvents: hostedEvents,
      requestedEvents: [],
      isLoading: false,
      error: null,
      refreshEvents: jest.fn().mockResolvedValue(undefined),
      refreshRequestedEvents: jest.fn().mockResolvedValue(undefined),
    });
  });

  it('offers Share with friends for the created plan and shares it as the host', async () => {
    mockRouteParams = { showEventCreatedBadge: true, createdEventId: createdEvent.id };
    render(<MyEventsScreen />);

    await waitFor(() => expect(screen.getByText('Plan created')).toBeTruthy());
    expect(screen.getByText('Invite friends who might want to come.')).toBeTruthy();
    expect(mockSetParams).toHaveBeenCalledWith({
      showEventCreatedBadge: false,
      createdEventId: undefined,
    });

    fireEvent.press(screen.getByTestId('plan-created-share-button'));
    expect(mockSharePlan).toHaveBeenCalledWith(
      expect.objectContaining({
        id: createdEvent.id,
        title: createdEvent.title,
        isParticipant: true,
        analyticsParams: expect.objectContaining({ group_type: createdEvent.groupType }),
      }),
      { entry: 'post_create' },
    );
  });

  it('keeps the plain toast when the created plan is unknown', async () => {
    mockRouteParams = { showEventCreatedBadge: true };
    render(<MyEventsScreen />);

    await waitFor(() => expect(screen.getByText('Plan created')).toBeTruthy());
    expect(screen.queryByTestId('plan-created-share-button')).toBeNull();
  });
});
