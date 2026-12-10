import type { NavigatorScreenParams } from '@react-navigation/native';

export type RootStackParamList = {
  Splash: undefined;
  Main: NavigatorScreenParams<RootTabParamList> | undefined;
  Onboarding: undefined;
  EventDetails: {
    eventId: string;
    origin?: 'Events' | 'MyEvents';
    showEventUpdatedBadge?: boolean;
    readOnly?: boolean;
    hideBottomCTA?: boolean;
  };
  EventDetailsOverlay: {
    eventId: string;
    readOnly?: true;
    hideBottomCTA?: boolean;
  };
  OneToOneHub: {
    conversationId: number;
    eventId: number;
    title: string;
  };
  JoinRequest: {
    conversationId?: number;
    eventId: number;
    includeApproved?: boolean;
  };
  ChatThread: undefined;
  CreateEvent: { editEventId?: string | null } | undefined;
  EditProfile: undefined;

  PastEvents: undefined;
  Notifications: undefined;
  PrivacyPolicy: undefined;
  Help: undefined;
  HelpContact: undefined;
  HelpFAQ: undefined;
  HelpFeedback: undefined;
  AdminSupportInbox: undefined;
  AdminSupportSubmission: { submissionId: number };
  Login: undefined;
};

export type RootTabParamList = {
  Events:
    | {
        showEventReportedBadge?: boolean;
        showEventDeletedBadge?: boolean;
        showEventLeftBadge?: boolean;
        showWelcomeBadge?: boolean;
        notificationNotice?: 'unavailable';
      }
    | undefined;
  MyEvents:
    | {
        showEventCreatedBadge?: boolean;
        /** The plan just created, offered for sharing from the created toast. */
        createdEventId?: string;
        showEventDeletedBadge?: boolean;
      }
    | undefined;
  Create: { editEventId?: string | null };
  Profile: { showProfileUpdatedBadge?: boolean } | undefined;
  Messages: undefined;
};
