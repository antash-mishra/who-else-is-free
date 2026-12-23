/**
 * Rendering tests for ChatThreadScreen
 * Tests message display, send functionality, retry mechanism, loading states, and WebSocket status
 */

import React from 'react';
import { act, fireEvent, waitFor } from '@testing-library/react-native';
import { FlatList, Platform, StyleSheet } from 'react-native';
import { StackActions } from '@react-navigation/native';
import {
  AndroidSoftInputModes,
  KeyboardController,
  KeyboardEvents,
} from 'react-native-keyboard-controller';

import ChatThreadScreen from '../ChatThreadScreen';
import {
  render,
  createMockUseAuth,
  createMockUseChat,
  createMockUseEvents,
} from '../../__tests__/utils/testUtils';
import {
  mockUsers,
  mockConversations,
  mockMessages,
  mockPendingMessage,
  mockFailedMessage,
  mockEvents,
  mockJoinRequests,
} from '../../__tests__/mocks/mockData';
import { mockNavigation } from '../../__tests__/mocks/mockModules';
import { spacing } from '@theme/index';

// Mock the context hooks
jest.mock('@context/AuthContext', () => ({
  useAuth: jest.fn(),
}));

jest.mock('@context/ChatContext', () => ({
  useChat: jest.fn(),
}));

jest.mock('@context/EventsContext', () => ({
  useEvents: jest.fn(),
}));

// Mock components
jest.mock('@components/ScreenContainer', () => {
  const { View } = require('react-native');
  return ({ children }: { children: React.ReactNode }) => (
    <View testID="screen-container">{children}</View>
  );
});

jest.mock('@components/EventActionOverlay', () => {
  const React = require('react');
  const { Pressable, Text, View } = require('react-native');

  return ({
    isVisible,
    onBackdropPress,
    type,
    items,
    onReportMessageChange,
    onSubmitReport,
    reportMessage,
    reportError,
    placeholder,
    title,
    confirmLabel,
    cancelLabel,
    onConfirm,
    onCancel,
  }: {
    isVisible: boolean;
    onBackdropPress?: () => void;
    type: string;
    items?: Array<{ label: string; onPress: () => void }>;
    onReportMessageChange?: (text: string) => void;
    onSubmitReport?: () => void;
    reportMessage?: string;
    reportError?: string | null;
    placeholder?: string;
    title?: string;
    confirmLabel?: string;
    cancelLabel?: string;
    onConfirm?: () => void;
    onCancel?: () => void;
  }) => {
    if (!isVisible) {
      return null;
    }

    if (type === 'confirm') {
      return (
        <View testID="action-overlay-confirm">
          <Text>{title}</Text>
          <Pressable testID="confirm-action" onPress={onConfirm}>
            <Text>{confirmLabel}</Text>
          </Pressable>
          <Pressable testID="cancel-action" onPress={onCancel}>
            <Text>{cancelLabel}</Text>
          </Pressable>
        </View>
      );
    }

    if (type === 'menu') {
      return (
        <View testID="action-overlay-menu">
          {items?.map((item, index) => (
            <Pressable key={item.label} testID={`menu-item-${index}`} onPress={item.onPress}>
              <Text>{item.label}</Text>
            </Pressable>
          ))}
          <Pressable testID="menu-backdrop" onPress={onBackdropPress} />
        </View>
      );
    }

    if (type === 'report') {
      return (
        <View testID="action-overlay-report">
          {placeholder ? <Text testID="report-placeholder">{placeholder}</Text> : null}
          <Pressable testID="report-input" onPress={() => onReportMessageChange?.('Reason')}>
            <Text>{reportMessage ?? ''}</Text>
          </Pressable>
          {reportError ? <Text>{reportError}</Text> : null}
          <Pressable testID="submit-report" onPress={onSubmitReport}>
            <Text>Submit Report</Text>
          </Pressable>
          <Pressable testID="report-backdrop" onPress={onBackdropPress} />
        </View>
      );
    }

    return null;
  };
});

// Import mocked modules
import { useAuth } from '@context/AuthContext';
import { useChat } from '@context/ChatContext';
import { useEvents } from '@context/EventsContext';

const mockedUseAuth = useAuth as jest.Mock;
const mockedUseChat = useChat as jest.Mock;
const mockedUseEvents = useEvents as jest.Mock;

describe('ChatThreadScreen Rendering', () => {
  const mockSendMessage = jest.fn();
  const mockRetryMessage = jest.fn();
  const mockSetActiveConversation = jest.fn();
  const mockRefreshJoinRequests = jest.fn().mockResolvedValue(undefined);
  const mockRefreshConversations = jest.fn().mockResolvedValue(undefined);

  const today = new Date();
  const todayKey = `${today.getFullYear()}-${String(today.getMonth() + 1).padStart(2, '0')}-${String(today.getDate()).padStart(2, '0')}`;

  const setupMocks = (
    overrides: {
      authOverrides?: object;
      chatOverrides?: object;
      eventsOverrides?: object;
    } = {},
  ) => {
    mockedUseAuth.mockReturnValue(
      createMockUseAuth({ user: mockUsers[0], ...overrides.authOverrides })(),
    );
    mockedUseChat.mockReturnValue(
      createMockUseChat({
        activeConversationId: 1,
        conversations: mockConversations,
        messages: mockMessages,
        sendMessage: mockSendMessage,
        retryMessage: mockRetryMessage,
        setActiveConversation: mockSetActiveConversation,
        refreshJoinRequests: mockRefreshJoinRequests,
        refreshConversations: mockRefreshConversations,
        isConnecting: false,
        error: null,
        joinRequestsByConversation: {},
        ...overrides.chatOverrides,
      })(),
    );
    mockedUseEvents.mockReturnValue(
      createMockUseEvents({ events: mockEvents, ...overrides.eventsOverrides })(),
    );
  };

  beforeEach(() => {
    jest.clearAllMocks();
    mockNavigation.canGoBack.mockReturnValue(true);
    mockNavigation.isFocused.mockReturnValue(true);
    mockNavigation.getState.mockReturnValue({ routes: [], index: 0 });
  });

  describe('Message List Rendering', () => {
    it('should render messages in a FlatList', () => {
      setupMocks();
      const { getByText } = render(<ChatThreadScreen />);

      // Body shares its Text node with the inline timestamp, so match a substring.
      expect(getByText(/Hello everyone!/)).toBeTruthy();
      expect(getByText(/Hi there! Looking forward to the meetup/)).toBeTruthy();
      expect(getByText(/See you soon!/)).toBeTruthy();
    });

    it('anchors the list at the newest message instead of scrolling to it', () => {
      setupMocks();
      const list = render(<ChatThreadScreen />).UNSAFE_getByType(FlatList);
      expect(list.props.inverted).toBe(true);
      expect(list.props.data.map((message: { id: string }) => message.id)).toEqual(
        mockMessages.map((message) => message.id).reverse(),
      );
      // iOS would otherwise jump to the newest message on a status bar tap.
      expect(list.props.scrollsToTop).toBe(false);
    });

    it('returns to the newest message when one arrives, not when the chat opens or refreshes', () => {
      const scrollToOffset = jest.spyOn(FlatList.prototype, 'scrollToOffset').mockImplementation();
      setupMocks();
      const view = render(<ChatThreadScreen />);
      setupMocks({ chatOverrides: { messages: [...mockMessages] } });
      view.rerender(<ChatThreadScreen />);
      expect(scrollToOffset).not.toHaveBeenCalled();

      const newest = { ...mockMessages[mockMessages.length - 1], id: 'new', body: 'Just now' };
      setupMocks({ chatOverrides: { messages: [...mockMessages, newest] } });
      view.rerender(<ChatThreadScreen />);
      expect(scrollToOffset).toHaveBeenCalledWith({ offset: 0, animated: true });
      scrollToOffset.mockRestore();
    });

    it('opens normal plan details without a bottom CTA from the group header', () => {
      setupMocks();
      const view = render(<ChatThreadScreen />);
      fireEvent.press(view.getByTestId('chat-event-info-button'));
      expect(mockNavigation.navigate).toHaveBeenCalledWith('EventDetails', {
        eventId: String(mockConversations[0].eventId),
        hideBottomCTA: true,
      });
      expect(view.queryByTestId('chat-person-actions-button')).toBeNull();
    });

    it('should display conversation title in header', () => {
      setupMocks();
      const { getByText } = render(<ChatThreadScreen />);

      expect(getByText('Coffee Meetup Chat')).toBeTruthy();
    });

    it('should render "Group" and the member count subtitle in group mode', () => {
      setupMocks({
        chatOverrides: {
          conversations: [
            {
              ...mockConversations[0],
              event: {
                ...mockConversations[0].event!,
                dateLabel: 'Today',
                eventDate: undefined,
              },
            },
          ],
        },
        eventsOverrides: { events: [] },
      });
      const { getByText } = render(<ChatThreadScreen />);

      // Subtitle: "Group · 2 members" (memberIds: [1, 2]) — two parts, dot separator.
      expect(getByText('Group')).toBeTruthy();
      expect(getByText('2 members')).toBeTruthy();
    });

    it('should render counterpart name and "<plan name>, <date>" subtitle in 1:1 mode', () => {
      setupMocks({
        chatOverrides: {
          conversations: [
            {
              ...mockConversations[0],
              event: {
                ...mockConversations[0].event!,
                groupType: 'Single',
                dateLabel: 'Today',
                eventDate: undefined,
              },
            },
          ],
        },
        eventsOverrides: { events: [] },
      });
      const { getByText } = render(<ChatThreadScreen />);

      expect(getByText('Liam Test')).toBeTruthy();
      expect(getByText('Coffee Meetup')).toBeTruthy();
      expect(getByText('Today')).toBeTruthy();
    });

    it('should render own messages with appropriate styling', () => {
      setupMocks();
      const { getByText } = render(<ChatThreadScreen />);

      // Messages from current user (id: 1)
      const ownMessage = getByText(/Hello everyone!/);
      expect(ownMessage).toBeTruthy();
    });

    it('should render other user messages', () => {
      setupMocks();
      const { getByText } = render(<ChatThreadScreen />);

      // Message from user id: 2
      const otherMessage = getByText(/Hi there! Looking forward to the meetup/);
      expect(otherMessage).toBeTruthy();
    });

    it('should render system messages for join notifications', () => {
      const systemMessage = {
        id: 'sys-1',
        conversationId: 1,
        senderId: 0,
        body: 'John joined the chat',
        createdAt: new Date().toISOString(),
      };
      setupMocks({
        chatOverrides: { messages: [systemMessage] },
      });
      const { getByText } = render(<ChatThreadScreen />);

      expect(getByText('John')).toBeTruthy();
      expect(getByText(' joined the chat')).toBeTruthy();
    });

    it('should render system messages for event detail updates', () => {
      const systemMessage = {
        id: 'sys-2',
        conversationId: 1,
        senderId: 1,
        body: 'Updated Event Detail',
        createdAt: new Date().toISOString(),
      };
      setupMocks({
        chatOverrides: { messages: [systemMessage] },
      });
      const { getByText } = render(<ChatThreadScreen />);

      expect(getByText('Updated Event Detail')).toBeTruthy();
    });
  });

  describe('Send Message Input', () => {
    it('should render message input field', () => {
      setupMocks();
      const { getByPlaceholderText } = render(<ChatThreadScreen />);

      expect(getByPlaceholderText('Write a message')).toBeTruthy();
    });

    it('should render send button', () => {
      setupMocks();
      const { getByLabelText } = render(<ChatThreadScreen />);

      expect(getByLabelText('Send message')).toBeTruthy();
    });

    it('should update input value on text change', () => {
      setupMocks();
      const { getByPlaceholderText } = render(<ChatThreadScreen />);

      const input = getByPlaceholderText('Write a message');
      fireEvent.changeText(input, 'Test message');

      expect(input.props.value).toBe('Test message');
    });

    it('should call sendMessage when send button is pressed with text', () => {
      setupMocks();
      const { getByPlaceholderText, getByLabelText } = render(<ChatThreadScreen />);

      const input = getByPlaceholderText('Write a message');
      fireEvent.changeText(input, 'Hello!');

      const sendButton = getByLabelText('Send message');
      fireEvent.press(sendButton);

      expect(mockSendMessage).toHaveBeenCalledWith(1, 'Hello!');
    });

    it('should not send empty messages', () => {
      setupMocks();
      const { getByLabelText } = render(<ChatThreadScreen />);

      const sendButton = getByLabelText('Send message');
      fireEvent.press(sendButton);

      expect(mockSendMessage).not.toHaveBeenCalled();
    });

    it('should clear input after sending message', () => {
      setupMocks();
      const { getByPlaceholderText, getByLabelText } = render(<ChatThreadScreen />);

      const input = getByPlaceholderText('Write a message');
      fireEvent.changeText(input, 'Hello!');

      const sendButton = getByLabelText('Send message');
      fireEvent.press(sendButton);

      expect(input.props.value).toBe('');
    });
  });

  describe('Message Retry on Failed Messages', () => {
    it('should display "Couldn\'t send. Tap to retry." for failed messages', () => {
      setupMocks({
        chatOverrides: { messages: [mockFailedMessage] },
      });
      const { getByText } = render(<ChatThreadScreen />);

      expect(getByText("Couldn't send. Tap to retry.")).toBeTruthy();
    });

    it('should call retryMessage when tapping on failed message', () => {
      setupMocks({
        chatOverrides: { messages: [mockFailedMessage] },
      });
      const { getByText } = render(<ChatThreadScreen />);

      const failedMessageText = getByText(/Failed to send/);
      fireEvent.press(failedMessageText);

      expect(mockRetryMessage).toHaveBeenCalledWith(1, mockFailedMessage);
    });

    it('should display "Sending…" for pending messages', () => {
      setupMocks({
        chatOverrides: { messages: [mockPendingMessage] },
      });
      const { getByText } = render(<ChatThreadScreen />);

      expect(getByText('Sending…')).toBeTruthy();
    });
  });

  describe('Loading and Connection States', () => {
    it('should show the connection status indicator when isConnecting is true', () => {
      setupMocks({
        chatOverrides: { isConnecting: true },
      });
      const { getByTestId, getByText } = render(<ChatThreadScreen />);

      expect(getByTestId('chat-connection-status')).toBeTruthy();
      expect(getByText('Connecting')).toBeTruthy();
    });

    it('should keep the member/date subtitle visible while connecting', () => {
      setupMocks({
        chatOverrides: { isConnecting: true },
      });
      const { getByText } = render(<ChatThreadScreen />);

      // Subtitle is NOT replaced by the connecting indicator
      expect(getByText('Group')).toBeTruthy();
      expect(getByText('2 members')).toBeTruthy();
    });

    it('should display the thread error banner when a thread error exists', () => {
      setupMocks({
        chatOverrides: { threadError: 'Connection failed' },
      });
      const { getByText } = render(<ChatThreadScreen />);

      expect(getByText('Connection failed')).toBeTruthy();
    });

    it('should not show connecting indicator when connected', () => {
      setupMocks({
        chatOverrides: { isConnecting: false },
      });
      const { queryByTestId, queryByText } = render(<ChatThreadScreen />);

      expect(queryByTestId('chat-connection-status')).toBeNull();
      expect(queryByText('Connecting')).toBeNull();
    });
  });

  describe('Empty Conversation State', () => {
    it('should render with no messages', () => {
      setupMocks({
        chatOverrides: { messages: [] },
      });
      const { getByPlaceholderText } = render(<ChatThreadScreen />);

      // Should still show input field
      expect(getByPlaceholderText('Write a message')).toBeTruthy();
    });
  });

  describe('Navigation', () => {
    it('should navigate back when back button is pressed', () => {
      setupMocks();
      const { getByLabelText } = render(<ChatThreadScreen />);
      fireEvent.press(getByLabelText('Go back'));

      expect(mockSetActiveConversation).toHaveBeenCalledWith(null);
    });

    it('should show the loading shell when no active conversation is selected', () => {
      setupMocks({
        chatOverrides: { activeConversationId: null },
      });
      const { queryByTestId } = render(<ChatThreadScreen />);

      expect(queryByTestId('screen-container')).toBeTruthy();
      expect(mockRefreshConversations).not.toHaveBeenCalled();
    });

    it('should not issue an extra goBack while swipe-back is removing the route', () => {
      let activeConversationId: number | null = 1;
      const listeners: Record<string, (event?: any) => void> = {};
      (mockNavigation.addListener as jest.Mock).mockImplementation(
        (eventName: string, callback: (event?: any) => void) => {
          listeners[eventName] = callback;
          return jest.fn();
        },
      );
      mockedUseChat.mockImplementation(() =>
        createMockUseChat({
          activeConversationId,
          conversations: activeConversationId == null ? [] : mockConversations,
          messages: mockMessages,
          sendMessage: mockSendMessage,
          retryMessage: mockRetryMessage,
          setActiveConversation: mockSetActiveConversation,
          refreshJoinRequests: mockRefreshJoinRequests,
          refreshConversations: mockRefreshConversations,
          isConnecting: false,
          error: null,
          joinRequestsByConversation: {},
        })(),
      );
      mockedUseAuth.mockReturnValue(createMockUseAuth({ user: mockUsers[0] })());
      mockedUseEvents.mockReturnValue(createMockUseEvents({ events: mockEvents })());

      const { rerender } = render(<ChatThreadScreen />);

      act(() => {
        listeners.beforeRemove?.();
        activeConversationId = null;
        rerender(<ChatThreadScreen />);
      });

      expect(mockNavigation.goBack).not.toHaveBeenCalled();
    });

    it('should pop the thread together with a sheet above it when the conversation is cleared', () => {
      let activeConversationId: number | null = 1;
      mockNavigation.isFocused.mockReturnValue(false);
      (mockNavigation.getState as jest.Mock).mockReturnValue({
        index: 2,
        routes: [
          { key: 'notifications-key', name: 'Notifications' },
          { key: 'test-key', name: 'ChatThread' },
          { key: 'join-request-key', name: 'JoinRequest' },
        ],
      });
      mockedUseChat.mockImplementation(() =>
        createMockUseChat({
          activeConversationId,
          conversations: activeConversationId == null ? [] : mockConversations,
          messages: mockMessages,
          sendMessage: mockSendMessage,
          retryMessage: mockRetryMessage,
          setActiveConversation: mockSetActiveConversation,
          refreshJoinRequests: mockRefreshJoinRequests,
          refreshConversations: mockRefreshConversations,
          isConnecting: false,
          error: null,
          joinRequestsByConversation: {},
        })(),
      );
      mockedUseAuth.mockReturnValue(createMockUseAuth({ user: mockUsers[0] })());
      mockedUseEvents.mockReturnValue(createMockUseEvents({ events: mockEvents })());

      const { rerender } = render(<ChatThreadScreen />);

      act(() => {
        activeConversationId = null;
        rerender(<ChatThreadScreen />);
      });

      expect(mockNavigation.goBack).not.toHaveBeenCalled();
      expect(mockNavigation.dispatch).toHaveBeenCalledWith(StackActions.pop(2));
    });

    it('should clear active conversation after the chat route closes', () => {
      const listeners: Record<string, (event?: any) => void> = {};
      (mockNavigation.addListener as jest.Mock).mockImplementation(
        (eventName: string, callback: (event?: any) => void) => {
          listeners[eventName] = callback;
          return jest.fn();
        },
      );
      setupMocks();

      render(<ChatThreadScreen />);

      act(() => {
        listeners.transitionEnd?.({ data: { closing: true } });
      });

      expect(mockSetActiveConversation).toHaveBeenCalledWith(null);
    });
  });

  describe('Join Request Badge', () => {
    it('should display join request icon for group event host with pending count badge', () => {
      const groupHostConversation = {
        ...mockConversations[0],
        id: 99,
        eventId: 1,
        event: {
          id: 1,
          userId: 1,
          title: 'Coffee Meetup',
          location: 'Central Park',
          time: '10:00',
          dateLabel: 'Today',
          groupType: 'Group',
        },
      };
      setupMocks({
        chatOverrides: {
          activeConversationId: 99,
          conversations: [groupHostConversation],
          joinRequestsByConversation: {
            99: [
              {
                id: 1,
                eventId: 1,
                userId: 3,
                message: 'Hi',
                status: 'pending',
                createdAt: '',
                requester: { id: 3, name: 'User' },
              },
            ],
          },
        },
      });
      const { getByLabelText, getByText } = render(<ChatThreadScreen />);

      expect(getByLabelText('View requests')).toBeTruthy();
      expect(getByText('1')).toBeTruthy();
    });

    it('should display group pending count from event-scoped request cache', () => {
      setupMocks({
        chatOverrides: {
          activeConversationId: 1,
          joinRequestsByConversation: {
            [-1]: [
              {
                id: 1,
                eventId: 1,
                userId: 3,
                message: 'Hi',
                status: 'pending',
                createdAt: '',
                requester: { id: 3, name: 'User' },
              },
            ],
          },
        },
      });
      const { getByLabelText, getByText } = render(<ChatThreadScreen />);

      expect(getByLabelText('View requests')).toBeTruthy();
      expect(getByText('1')).toBeTruthy();
    });

    it('should not display join request icon for group events when only approved requests exist', () => {
      setupMocks({
        chatOverrides: {
          activeConversationId: 1,
          joinRequestsByConversation: {
            1: [
              {
                id: 1,
                eventId: 1,
                userId: 3,
                message: 'Hi',
                status: 'approved',
                createdAt: '',
                requester: { id: 3, name: 'User' },
              },
            ],
          },
        },
      });
      const { queryByLabelText } = render(<ChatThreadScreen />);

      expect(queryByLabelText('View requests')).toBeNull();
    });

    it('should not display join request icon inside a 1:1 private chat', () => {
      const singleHostConversation = {
        ...mockConversations[0],
        id: 99,
        eventId: 2,
        event: {
          id: 2,
          userId: 1,
          title: 'Hiking Adventure',
          location: 'Mountain Trail',
          time: '08:00',
          dateLabel: 'Tmrw',
          groupType: 'Single',
        },
      };
      setupMocks({
        chatOverrides: {
          activeConversationId: 99,
          conversations: [singleHostConversation],
          joinRequestsByConversation: {
            99: [
              {
                id: 1,
                eventId: 2,
                userId: 3,
                message: 'Hi',
                status: 'pending',
                createdAt: '',
                requester: { id: 3, name: 'User A' },
              },
              {
                id: 2,
                eventId: 2,
                userId: 4,
                message: 'Hello',
                status: 'pending',
                createdAt: '',
                requester: { id: 4, name: 'User B' },
              },
            ],
          },
        },
      });
      const { queryByLabelText, queryByText } = render(<ChatThreadScreen />);

      expect(queryByLabelText('View requests')).toBeNull();
      expect(queryByText('2')).toBeNull();
    });

    it('should not display join request icon when no pending requests exist', () => {
      const groupHostConversation = {
        ...mockConversations[0],
        id: 99,
        eventId: 1,
        event: {
          id: 1,
          userId: 1,
          title: 'Coffee Meetup',
          location: 'Central Park',
          time: '10:00',
          dateLabel: 'Today',
          groupType: 'Group',
        },
      };
      setupMocks({
        chatOverrides: {
          activeConversationId: 99,
          conversations: [groupHostConversation],
          joinRequestsByConversation: {
            99: [
              {
                id: 1,
                eventId: 1,
                userId: 3,
                message: 'Hi',
                status: 'approved',
                createdAt: '',
                requester: { id: 3, name: 'User' },
              },
            ],
          },
        },
      });
      const { queryByLabelText, queryByText } = render(<ChatThreadScreen />);

      expect(queryByLabelText('View requests')).toBeNull();
      expect(queryByText('1')).toBeNull();
    });

    it('should not display join request badge when user is not host', () => {
      const groupHostConversation = {
        ...mockConversations[0],
        id: 99,
        eventId: 1,
        event: {
          id: 1,
          userId: 1,
          title: 'Coffee Meetup',
          location: 'Central Park',
          time: '10:00',
          dateLabel: 'Today',
          groupType: 'Group',
        },
      };
      setupMocks({
        authOverrides: { user: mockUsers[1] }, // User id: 2, not the host
        chatOverrides: {
          activeConversationId: 99,
          conversations: [groupHostConversation],
          joinRequestsByConversation: {
            99: [
              {
                id: 1,
                eventId: 1,
                userId: 3,
                message: 'Hi',
                status: 'pending',
                createdAt: '',
                requester: { id: 3, name: 'User' },
              },
            ],
          },
        },
      });
      const { queryByLabelText } = render(<ChatThreadScreen />);

      expect(queryByLabelText('View requests')).toBeNull();
    });
  });

  describe('Single Chat Header Actions', () => {
    const singleConversation = {
      id: 55,
      createdBy: 1,
      title: null,
      memberIds: [1, 2],
      participants: [
        { id: 1, name: 'Ava Test' },
        { id: 2, name: 'Liam Test', avatar: 'https://example.com/liam.jpg' },
      ],
      displayName: 'One-on-One Chat',
      unreadCount: 0,
      eventId: 7,
      event: {
        id: 7,
        userId: 1,
        title: 'One-on-One Event',
        location: 'Cafe',
        time: '6:00 PM',
        dateLabel: 'Today',
        eventDate: mockEvents[0].eventDate,
        groupType: 'Single',
        coverKey: 'coffee',
      },
    };

    const singleEvent = {
      ...mockEvents[0],
      id: '7',
      ownerId: 1,
      title: 'One-on-One Event',
      location: 'Cafe',
      time: '6:00 PM',
      groupType: 'Single' as const,
      imageUri: 'https://example.com/event-cover.jpg',
    };

    it('opens plan details from the single-chat header without opening person actions', () => {
      setupMocks({
        chatOverrides: {
          activeConversationId: 55,
          conversations: [singleConversation],
          messages: [],
        },
        eventsOverrides: { events: [singleEvent] },
      });

      const view = render(<ChatThreadScreen />);
      fireEvent.press(view.getByTestId('chat-event-info-button'));

      expect(mockNavigation.navigate).toHaveBeenCalledWith('EventDetails', {
        eventId: '7',
        hideBottomCTA: true,
      });
      expect(view.queryByTestId('action-overlay-menu')).toBeNull();
    });

    it('should open the member action menu from the single-chat header', () => {
      setupMocks({
        chatOverrides: {
          activeConversationId: 55,
          conversations: [singleConversation],
          messages: [],
        },
        eventsOverrides: {
          events: [singleEvent],
        },
      });

      const { getByTestId, getByText } = render(<ChatThreadScreen />);

      fireEvent.press(getByTestId('chat-person-actions-button'));

      expect(getByTestId('action-overlay-menu')).toBeTruthy();
      expect(getByText('Report & block Liam')).toBeTruthy();
      expect(getByText('Remove Liam')).toBeTruthy();
    });

    it('should confirm before opening the report prompt, matching Event Details', () => {
      setupMocks({
        chatOverrides: {
          activeConversationId: 55,
          conversations: [singleConversation],
          messages: [],
        },
        eventsOverrides: {
          events: [singleEvent],
        },
      });

      const { getByTestId, getByText, queryByTestId } = render(<ChatThreadScreen />);

      fireEvent.press(getByTestId('chat-person-actions-button'));
      fireEvent.press(getByTestId('menu-item-0'));

      expect(getByTestId('action-overlay-confirm')).toBeTruthy();
      expect(getByText('Report & block Liam?')).toBeTruthy();
      expect(queryByTestId('action-overlay-report')).toBeNull();

      fireEvent.press(getByTestId('confirm-action'));

      expect(queryByTestId('action-overlay-confirm')).toBeNull();
      expect(getByTestId('action-overlay-report')).toBeTruthy();
      expect(getByText("Tell us why you're reporting Liam")).toBeTruthy();
    });

    it('should remove the counterpart from the single-chat header menu', async () => {
      const mockAuthFetch = jest.fn().mockResolvedValue({ ok: true });

      setupMocks({
        authOverrides: {
          authFetch: mockAuthFetch,
          token: 'mock-token',
        },
        chatOverrides: {
          activeConversationId: 55,
          conversations: [singleConversation],
          messages: [],
        },
        eventsOverrides: {
          events: [singleEvent],
        },
      });

      const { getByTestId } = render(<ChatThreadScreen />);

      fireEvent.press(getByTestId('chat-person-actions-button'));
      fireEvent.press(getByTestId('menu-item-1'));

      await waitFor(() => {
        expect(mockAuthFetch).toHaveBeenCalledWith(
          expect.stringContaining('/api/events/7/chat/members/2'),
          expect.objectContaining({ method: 'DELETE' }),
        );
        expect(mockRefreshConversations).toHaveBeenCalled();
        expect(mockSetActiveConversation).toHaveBeenCalledWith(null);
      });
    });
  });

  describe('Platform Keyboard Behavior', () => {
    const originalPlatform = Platform.OS;

    afterEach(() => {
      Object.defineProperty(Platform, 'OS', { value: originalPlatform });
    });

    it('should keep Android composer bottom gap without extra footer spacing', () => {
      setupMocks();
      Object.defineProperty(Platform, 'OS', { value: 'android' });

      const { getByTestId } = render(<ChatThreadScreen />);

      expect(
        StyleSheet.flatten(getByTestId('chat-composer-container').props.style).paddingBottom,
      ).toBe(spacing.sm);
      expect(KeyboardController.setInputMode).toHaveBeenCalledWith(
        AndroidSoftInputModes.SOFT_INPUT_ADJUST_NOTHING,
      );
      expect(KeyboardEvents.addListener).toHaveBeenCalledWith(
        'keyboardWillShow',
        expect.any(Function),
      );
      expect(KeyboardEvents.addListener).toHaveBeenCalledWith(
        'keyboardWillHide',
        expect.any(Function),
      );
    });

    it('should still render composer on iOS', () => {
      setupMocks();
      Object.defineProperty(Platform, 'OS', { value: 'ios' });

      const { getByPlaceholderText, getByLabelText, getByTestId } = render(<ChatThreadScreen />);

      expect(getByPlaceholderText('Write a message')).toBeTruthy();
      expect(getByLabelText('Send message')).toBeTruthy();
      expect(
        StyleSheet.flatten(getByTestId('chat-composer-container').props.style).paddingBottom,
      ).toBe(spacing.xs);
      expect(KeyboardController.setInputMode).not.toHaveBeenCalled();
    });

    it('should render composer on Android', () => {
      setupMocks();
      Object.defineProperty(Platform, 'OS', { value: 'android' });

      const { getByPlaceholderText, getByLabelText } = render(<ChatThreadScreen />);

      expect(getByPlaceholderText('Write a message')).toBeTruthy();
      expect(getByLabelText('Send message')).toBeTruthy();
    });
  });

  describe('Group host requests badge', () => {
    it('opens the JoinRequest sheet over the group thread with its conversation key', () => {
      setupMocks({
        chatOverrides: { joinRequestsByConversation: { 1: mockJoinRequests } },
      });
      const { getByLabelText } = render(<ChatThreadScreen />);

      fireEvent.press(getByLabelText('View requests'));

      expect(mockNavigation.navigate).toHaveBeenCalledWith('JoinRequest', {
        conversationId: 1,
        eventId: 1,
      });
    });
  });
});
