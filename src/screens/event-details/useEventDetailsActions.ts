import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import { InteractionManager } from 'react-native';

import { StackActions } from '@react-navigation/native';

import { API_BASE_URL } from '@api/config';
import { ActionMenuItem } from '@components/EventActionOverlay.prompts';
import { useAuth } from '@context/AuthContext';
import { ChatConversation, useChat } from '@context/ChatContext';
import { useEvents, UserEvent } from '@context/EventsContext';
import type { SharePlanOptions } from '@hooks/useSharePlan';
import { queuePlanLink } from '@navigation/planLinks';
import { AnalyticsParams, trackEvent } from '@services/analytics';
import { triggerHaptic } from '@services/haptics';
import { logger } from '@services/logger';

import {
  getJoinRequestError,
  getPlanReportError,
  JOIN_REQUEST_GENERIC_ERROR,
  PLAN_REPORT_GENERIC_ERROR,
} from './eventDetailsErrors';
import { EventDetailsNavigation } from './useEventDetailsData';

// Longer than the slowest sheet close (300ms modal) plus a frame.
const EXIT_FALLBACK_MS = 600;

type UseEventDetailsActionsArgs = {
  navigation: EventDetailsNavigation;
  origin: string;
  showEventUpdatedBadgeParam?: boolean;
  event: UserEvent | null;
  eventAnalyticsParams: AnalyticsParams;
  eventNumericId: number | null;
  requestStoreKey: number | null;
  eventConversation: ChatConversation | null | undefined;
  isOwner: boolean;
  isSingleEvent: boolean;
  isConversationMember: boolean;
  hasPendingRequest: boolean;
  setHasPendingRequest: (value: boolean) => void;
  setUserIntroMessage: (value: string | null) => void;
  setDisableHostRequestPolling: (value: boolean) => void;
  /** Share code of the plan link that opened this plan: join requests send `source: 'share'`. */
  shareCode?: string;
  /** Raise the join sheet once the screen settles, unless there is nothing to ask for. */
  openJoinSheet?: boolean;
  /** Monotonic key so reopening a share link on an already-mounted screen raises the join sheet again. */
  openJoinSheetKey?: number;
  /** Adds "Share plan" as the first More actions item (upcoming, non-read-only plans). */
  canSharePlan?: boolean;
  onSharePlan?: (options: SharePlanOptions) => void;
};

/**
 * Guest/owner actions for Event Details: join request send/cancel (with
 * sign-in redirect and auto-send after sign-in), edit, delete, report, leave,
 * CTA press, open chat, and the three-dot menu items. Owns the overlay/prompt
 * visibility state those flows drive.
 */
export const useEventDetailsActions = ({
  navigation,
  origin,
  showEventUpdatedBadgeParam,
  event,
  eventAnalyticsParams,
  eventNumericId,
  requestStoreKey,
  eventConversation,
  isOwner,
  isSingleEvent,
  isConversationMember,
  hasPendingRequest,
  setHasPendingRequest,
  setUserIntroMessage,
  setDisableHostRequestPolling,
  shareCode,
  openJoinSheet = false,
  openJoinSheetKey,
  canSharePlan = false,
  onSharePlan,
}: UseEventDetailsActionsArgs) => {
  const { deleteUserEvent, markEventRequested, unmarkEventRequested, markEventReported } =
    useEvents();
  const { user, token, authFetch } = useAuth();
  const { setActiveConversation, refreshConversations } = useChat();

  const [showInvitePrompt, setShowInvitePrompt] = useState(false);
  const [signInVisible, setSignInVisible] = useState(false);
  const [pendingSendAfterSignIn, setPendingSendAfterSignIn] = useState(false);
  const [inviteMessage, setInviteMessage] = useState('');
  const [inviteError, setInviteError] = useState<string | null>(null);
  const [isSendingInvite, setIsSendingInvite] = useState(false);
  const [showRequestSentBadge, setShowRequestSentBadge] = useState(false);
  const [showRequestCancelledBadge, setShowRequestCancelledBadge] = useState(false);
  const [showDeleteConfirm, setShowDeleteConfirm] = useState(false);
  const [deleteError, setDeleteError] = useState<string | null>(null);
  const [isDeleting, setIsDeleting] = useState(false);
  const [isCancellingRequest, setIsCancellingRequest] = useState(false);
  const [showReportPrompt, setShowReportPrompt] = useState(false);
  const [reportMessage, setReportMessage] = useState('');
  const [reportError, setReportError] = useState<string | null>(null);
  const [isSubmittingReport, setIsSubmittingReport] = useState(false);
  const [showMenuOverlay, setShowMenuOverlay] = useState(false);
  const [showViewIntroOverlay, setShowViewIntroOverlay] = useState(false);
  const [showLeaveConfirm, setShowLeaveConfirm] = useState(false);
  const [isLeaving, setIsLeaving] = useState(false);
  const [leaveError, setLeaveError] = useState<string | null>(null);
  const [showEventUpdatedBadge, setShowEventUpdatedBadge] = useState(false);

  // Leaving this screen while a sheet is still closing, or while the page under
  // it re-renders, crashed Fabric on iOS ("Attempt to recycle a mounted view").
  // Exits therefore close the sheet, wait for it to finish closing, and only
  // then navigate, one frame later so the sheet's removal commits first.
  const pendingExitRef = useRef<(() => void) | null>(null);
  const exitFallbackRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  const runPendingExit = useCallback(() => {
    const exit = pendingExitRef.current;
    if (!exit) return;
    pendingExitRef.current = null;
    if (exitFallbackRef.current) {
      clearTimeout(exitFallbackRef.current);
      exitFallbackRef.current = null;
    }
    requestAnimationFrame(exit);
  }, []);

  const exitAfterSheetCloses = (closeSheet: () => void, exit: () => void) => {
    pendingExitRef.current = exit;
    closeSheet();
    // Never strand the user if the sheet's close callback does not arrive.
    exitFallbackRef.current = setTimeout(runPendingExit, EXIT_FALLBACK_MS);
  };

  useEffect(
    () => () => {
      if (exitFallbackRef.current) clearTimeout(exitFallbackRef.current);
    },
    [],
  );

  // The memoized menu reads the latest share handler (it closes over the event).
  const onSharePlanRef = useRef(onSharePlan);
  useEffect(() => {
    onSharePlanRef.current = onSharePlan;
  }, [onSharePlan]);

  useEffect(() => {
    if (user && signInVisible) {
      setSignInVisible(false);
    }
  }, [user, signInVisible]);

  useEffect(() => {
    if (!showEventUpdatedBadgeParam) {
      return;
    }
    // Delay so the badge appears after the pop-to-EventDetails transition
    // settles. A prior `transitionEnd` listener missed the event because it
    // attached after `popTo` had already fired it, so no toast showed.
    const timer = setTimeout(() => setShowEventUpdatedBadge(true), 350);
    return () => clearTimeout(timer);
  }, [showEventUpdatedBadgeParam]);

  const shouldShowInvitePrompt = showInvitePrompt && !isOwner;

  // Plan links raise the join sheet the CTA opens, once the push transition
  // settles. Host, member and pending state may still be loading, so the
  // check runs then, from refs, and the send path guards it again (#217).
  const joinSheetBlockedRef = useRef(false);
  const joinSheetAnalyticsRef = useRef(eventAnalyticsParams);
  useEffect(() => {
    joinSheetBlockedRef.current = isOwner || isConversationMember || hasPendingRequest;
    joinSheetAnalyticsRef.current = eventAnalyticsParams;
  });
  const autoOpenHandledKeyRef = useRef<number | 'initial' | null>(null);
  const hasEvent = event != null;
  const joinSheetTriggerKey = openJoinSheetKey ?? 'initial';
  useEffect(() => {
    if (!openJoinSheet || !hasEvent || autoOpenHandledKeyRef.current === joinSheetTriggerKey) {
      return;
    }
    const task = InteractionManager.runAfterInteractions(() => {
      autoOpenHandledKeyRef.current = joinSheetTriggerKey;
      if (joinSheetBlockedRef.current) return;
      trackEvent('join_request_started', {
        ...joinSheetAnalyticsRef.current,
        source: 'share_link',
      }).catch(() => undefined);
      setShowInvitePrompt(true);
    });
    return () => task.cancel();
  }, [hasEvent, joinSheetTriggerKey, openJoinSheet]);

  const handleCtaPress = () => {
    // Pending state: CTA is disabled, actions handled via three-dot menu
    if (hasPendingRequest) {
      return;
    }
    if (isConversationMember) {
      return;
    }
    triggerHaptic('light');
    if (!showInvitePrompt) {
      trackEvent('join_request_started', {
        ...eventAnalyticsParams,
        source: 'event_details_cta',
      }).catch(() => undefined);
    }
    setShowInvitePrompt((prev) => !prev);
  };

  const handleOpenChat = () => {
    triggerHaptic('light');
    if (event && isOwner && isSingleEvent && eventNumericId != null && requestStoreKey != null) {
      navigation.navigate('OneToOneHub', {
        conversationId: requestStoreKey,
        eventId: eventNumericId,
        title: event.title,
      });
      return;
    }

    if (!eventConversation) {
      return;
    }
    setActiveConversation(eventConversation.id);
    navigation.push('ChatThread');
  };

  const handleSendInvite = useCallback(async () => {
    if (!event) {
      return;
    }
    if (!user || !token) {
      trackEvent('guest_join_requires_auth', {
        ...eventAnalyticsParams,
        source: 'event_details_invite',
      }).catch(() => undefined);
      setPendingSendAfterSignIn(true);
      setSignInVisible(true);
      return;
    }
    if (isOwner || isConversationMember) {
      // Signing in from the join sheet can turn the guest into the plan's host
      // or an existing member, who has nothing to ask for (#217).
      setShowInvitePrompt(false);
      setInviteMessage('');
      return;
    }
    if (isSendingInvite) {
      return;
    }
    const trimmed = inviteMessage.trim();
    if (!trimmed.length) {
      setInviteError('Add a short intro for the host.');
      return;
    }
    triggerHaptic('submit');
    setInviteError(null);
    setIsSendingInvite(true);
    trackEvent('join_request_submitted', eventAnalyticsParams).catch(() => undefined);
    let failureTracked = false;
    try {
      const response = await authFetch(`${API_BASE_URL}/api/events/${event.id}/chat/requests`, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          Authorization: `Bearer ${token}`,
        },
        body: JSON.stringify(
          shareCode ? { message: trimmed, source: 'share' } : { message: trimmed },
        ),
      });
      if (response.status === 409) {
        const conflict: { code?: string } = await response.json().catch(() => ({}));
        if (conflict.code === 'already_member') {
          // The server knows the user is in this plan before the app has
          // loaded their chats; load them instead of marking a request.
          setShowInvitePrompt(false);
          setInviteMessage('');
          trackEvent('join_request_failed', {
            ...eventAnalyticsParams,
            status_code: response.status,
            reason_category: 'already_member',
          }).catch(() => undefined);
          refreshConversations().catch((err) => {
            logger.error('Failed to refresh conversations after join conflict', err);
          });
          return;
        }
        setHasPendingRequest(true);
        markEventRequested(event.id);
        setInviteError(getJoinRequestError(response.status));
        trackEvent('join_request_failed', {
          ...eventAnalyticsParams,
          status_code: response.status,
          reason_category: 'duplicate_request',
        }).catch(() => undefined);
        return;
      }
      if (response.status === 401) {
        trackEvent('join_request_failed', {
          ...eventAnalyticsParams,
          status_code: response.status,
          reason_category: 'unauthorized',
        }).catch(() => undefined);
        setSignInVisible(true);
        return;
      }
      if (!response.ok) {
        logger.warn(`Join request failed: status=${response.status}`);
        if (response.status === 403) {
          failureTracked = true;
          trackEvent('join_request_failed', {
            ...eventAnalyticsParams,
            status_code: response.status,
            reason_category: 'forbidden',
          }).catch(() => undefined);
          setInviteError(getJoinRequestError(response.status));
          return;
        }
        if (response.status === 404) {
          failureTracked = true;
          trackEvent('join_request_failed', {
            ...eventAnalyticsParams,
            status_code: response.status,
            reason_category: 'not_found',
          }).catch(() => undefined);
          setInviteError(getJoinRequestError(response.status));
          return;
        }
        failureTracked = true;
        trackEvent('join_request_failed', {
          ...eventAnalyticsParams,
          status_code: response.status,
          reason_category: 'api_error',
        }).catch(() => undefined);
        setInviteError(getJoinRequestError(response.status));
        return;
      }
      setInviteMessage('');
      setShowInvitePrompt(false);
      setHasPendingRequest(true);
      markEventRequested(event.id);
      setShowRequestSentBadge(true);
      trackEvent('join_request_succeeded', eventAnalyticsParams).catch(() => undefined);
    } catch (err) {
      if (!failureTracked) {
        trackEvent('join_request_failed', {
          ...eventAnalyticsParams,
          reason_category: 'network_error',
        }).catch(() => undefined);
      }
      logger.error('Failed to send invite', err);
      setInviteError(JOIN_REQUEST_GENERIC_ERROR);
    } finally {
      setIsSendingInvite(false);
    }
  }, [
    authFetch,
    event,
    eventAnalyticsParams,
    inviteMessage,
    isConversationMember,
    isOwner,
    isSendingInvite,
    markEventRequested,
    refreshConversations,
    setHasPendingRequest,
    shareCode,
    token,
    user,
  ]);

  // Auto-send invite after sign-in completes.
  // handleSendInvite is intentionally omitted from the dependency list to keep
  // the original firing semantics: its identity changes every render (it
  // closes over per-render analytics params), and the effect must only re-run
  // when the sign-in state itself changes.
  useEffect(() => {
    if (user && token && pendingSendAfterSignIn) {
      setPendingSendAfterSignIn(false);
      handleSendInvite();
    }
  }, [user, token, pendingSendAfterSignIn]);

  // Signing in from this plan keeps it open, so the user sees their request
  // sent, or the plan as its host or member. New accounts finish onboarding.
  const handleSignInSuccess = (profileComplete: boolean) => {
    if (!profileComplete) {
      if (shareCode) {
        // Reopen this plan, join sheet and share source included, once the
        // new account finishes onboarding and Main mounts again.
        queuePlanLink({ code: shareCode, via: 'link', track: false });
      }
      navigation.reset({ index: 0, routes: [{ name: 'Onboarding' }] });
    }
  };

  const handleEdit = () => {
    if (!event) {
      return;
    }
    navigation.dispatch(StackActions.push('CreateEvent', { editEventId: event.id }));
  };

  const handleDeletePrompt = () => {
    setDeleteError(null);
    triggerHaptic('destructive');
    setShowDeleteConfirm(true);
  };

  const handleDelete = async () => {
    if (!event) {
      return;
    }
    if (isDeleting) {
      return;
    }
    triggerHaptic('destructive');
    setDeleteError(null);
    setIsDeleting(true);
    setDisableHostRequestPolling(true);
    let deleteSucceeded = false;
    try {
      await deleteUserEvent(event.id);
      deleteSucceeded = true;
      const targetTab = origin === 'MyEvents' ? 'MyEvents' : 'Events';
      exitAfterSheetCloses(
        () => setShowDeleteConfirm(false),
        () =>
          navigation.reset({
            index: 0,
            routes: [
              {
                name: 'Main',
                params: {
                  screen: targetTab,
                  params: { showEventDeletedBadge: true },
                },
              },
            ],
          }),
      );
    } catch (err) {
      logger.error('Failed to delete event', err);
      setDeleteError("Couldn't delete this plan. Please try again.");
    } finally {
      // On success the spinner stays until the screen is gone.
      if (!deleteSucceeded) setIsDeleting(false);
    }
  };

  const handleDeleteCancel = () => {
    if (isDeleting) {
      return;
    }
    setShowDeleteConfirm(false);
  };

  const handleCancelRequest = async () => {
    if (!event || !token) {
      return;
    }
    if (isCancellingRequest) {
      return;
    }
    triggerHaptic('submit');
    setIsCancellingRequest(true);
    try {
      const response = await authFetch(`${API_BASE_URL}/api/events/${event.id}/chat/requests/me`, {
        method: 'DELETE',
        headers: {
          Authorization: `Bearer ${token}`,
        },
      });
      if (!response.ok) {
        throw new Error('Unable to cancel request right now.');
      }
      setHasPendingRequest(false);
      unmarkEventRequested(event.id);
      setUserIntroMessage(null);
      setShowRequestCancelledBadge(true);
      trackEvent('join_request_cancelled', eventAnalyticsParams).catch(() => undefined);
    } catch (err) {
      logger.error('Failed to cancel request', err);
    } finally {
      setIsCancellingRequest(false);
    }
  };

  const handleSubmitReport = async () => {
    if (!event || !token) {
      return;
    }
    if (isSubmittingReport) {
      return;
    }
    const trimmed = reportMessage.trim();
    if (!trimmed.length) {
      setReportError("Please tell us why you're reporting this plan.");
      return;
    }
    triggerHaptic('submit');
    setReportError(null);
    setIsSubmittingReport(true);
    let reportSucceeded = false;
    try {
      const response = await authFetch(`${API_BASE_URL}/api/events/${event.id}/report`, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          Authorization: `Bearer ${token}`,
        },
        body: JSON.stringify({ reason: trimmed }),
      });
      if (response.status === 409) {
        setReportError(getPlanReportError(response.status));
        return;
      }
      if (!response.ok) {
        setReportError(getPlanReportError(response.status));
        return;
      }
      trackEvent('event_reported', eventAnalyticsParams).catch(() => undefined);
      const reportedEventId = event.id;
      reportSucceeded = true;
      // The backend also cancels any pending request; shared state is updated
      // after navigating so this page does not re-render under the closing sheet.
      exitAfterSheetCloses(
        () => setShowReportPrompt(false),
        () => {
          navigation.reset({
            index: 0,
            routes: [
              {
                name: 'Main',
                params: {
                  screen: 'Events',
                  params: { showEventReportedBadge: true },
                },
              },
            ],
          });
          markEventReported(reportedEventId);
          unmarkEventRequested(reportedEventId);
          refreshConversations().catch((err) => {
            logger.error('Failed to refresh conversations after report', err);
          });
        },
      );
    } catch (err) {
      logger.error('Failed to submit report', err);
      setReportError(PLAN_REPORT_GENERIC_ERROR);
    } finally {
      // On success the spinner stays until the screen is gone.
      if (!reportSucceeded) setIsSubmittingReport(false);
    }
  };

  const replaceMenuOverlay = (fn: () => void) => {
    setShowMenuOverlay(false);
    fn();
  };

  const handleLeavePrompt = () =>
    replaceMenuOverlay(() => {
      triggerHaptic('destructive');
      setLeaveError(null);
      setShowLeaveConfirm(true);
    });

  const handleLeaveEvent = async () => {
    if (!event || !user || !token) {
      return;
    }
    if (isLeaving) {
      return;
    }
    triggerHaptic('destructive');
    setLeaveError(null);
    setIsLeaving(true);
    let leaveSucceeded = false;
    try {
      const response = await authFetch(
        `${API_BASE_URL}/api/events/${event.id}/chat/members/${user.id}`,
        {
          method: 'DELETE',
          headers: {
            Authorization: `Bearer ${token}`,
          },
        },
      );
      if (!response.ok) {
        throw new Error('leave failed');
      }
      const leftEventId = event.id;
      leaveSucceeded = true;
      // Membership changes are applied after navigating: refreshing first flipped
      // this page from member to non-member under the open sheet.
      exitAfterSheetCloses(
        () => setShowLeaveConfirm(false),
        () => {
          navigation.reset({
            index: 0,
            routes: [
              {
                name: 'Main',
                params: {
                  screen: 'Events',
                  params: { showEventLeftBadge: true },
                },
              },
            ],
          });
          unmarkEventRequested(leftEventId);
          refreshConversations().catch((err) => {
            logger.error('Failed to refresh conversations after leaving event', err);
          });
        },
      );
    } catch (err) {
      logger.error('Failed to leave event', err);
      setLeaveError("Couldn't leave this plan. Please try again.");
    } finally {
      // On success the spinner stays until the screen is gone.
      if (!leaveSucceeded) setIsLeaving(false);
    }
  };

  const handleLeaveCancel = () => {
    if (isLeaving) {
      return;
    }
    setShowLeaveConfirm(false);
  };

  const handleMenuReportEvent = () =>
    replaceMenuOverlay(() => {
      triggerHaptic('destructive');
      setReportMessage('');
      setReportError(null);
      setShowReportPrompt(true);
    });

  const handleMenuCancelRequest = () => {
    setShowMenuOverlay(false);
    handleCancelRequest();
  };

  const handleMenuViewIntro = () => replaceMenuOverlay(() => setShowViewIntroOverlay(true));

  const handleMenuEdit = () => replaceMenuOverlay(handleEdit);

  const handleMenuDelete = () => replaceMenuOverlay(handleDeletePrompt);

  // The system share sheet cannot present while the menu sheet is still
  // dismissing (iOS drops it), so it waits for the menu's onClosed; the link
  // request starts right away.
  const handleMenuShare = () => {
    const menuClosed = new Promise<void>((resolve) => {
      exitAfterSheetCloses(() => setShowMenuOverlay(false), resolve);
    });
    onSharePlanRef.current?.({ entry: 'menu', haptic: false, waitUntilReady: menuClosed });
  };

  const menuItems = useMemo<ActionMenuItem[]>(() => {
    const shareItems: ActionMenuItem[] = canSharePlan
      ? [{ label: 'Share plan', onPress: handleMenuShare }]
      : [];
    if (isOwner) {
      // Host: Share plan, Edit plan, Delete plan
      return [
        ...shareItems,
        { label: 'Edit plan', onPress: handleMenuEdit },
        { label: 'Delete plan', onPress: handleMenuDelete, destructive: true },
      ];
    }
    if (isConversationMember) {
      // Joined: share, intro, report, then destructive leave.
      return [
        ...shareItems,
        { label: 'View intro message', onPress: handleMenuViewIntro },
        {
          label: 'Report plan',
          onPress: handleMenuReportEvent,
        },
        { label: 'Leave plan', onPress: handleLeavePrompt, destructive: true },
      ];
    }
    if (hasPendingRequest) {
      // Pending: Share plan, View intro message, Cancel request, Report plan
      return [
        ...shareItems,
        { label: 'View intro message', onPress: handleMenuViewIntro },
        {
          label: 'Cancel request',
          onPress: handleMenuCancelRequest,
          loading: isCancellingRequest,
        },
        {
          label: 'Report plan',
          onPress: handleMenuReportEvent,
        },
      ];
    }
    // Not joined: Share plan, Report plan
    return [
      ...shareItems,
      {
        label: 'Report plan',
        onPress: handleMenuReportEvent,
      },
    ];
  }, [isOwner, isConversationMember, hasPendingRequest, isCancellingRequest, canSharePlan]);

  return {
    handleExitSheetClosed: runPendingExit,
    showInvitePrompt,
    setShowInvitePrompt,
    shouldShowInvitePrompt,
    signInVisible,
    setSignInVisible,
    handleSignInSuccess,
    inviteMessage,
    setInviteMessage,
    inviteError,
    setInviteError,
    isSendingInvite,
    showRequestSentBadge,
    setShowRequestSentBadge,
    showRequestCancelledBadge,
    setShowRequestCancelledBadge,
    showDeleteConfirm,
    deleteError,
    isDeleting,
    isCancellingRequest,
    showReportPrompt,
    setShowReportPrompt,
    reportMessage,
    setReportMessage,
    reportError,
    setReportError,
    isSubmittingReport,
    showMenuOverlay,
    setShowMenuOverlay,
    showViewIntroOverlay,
    setShowViewIntroOverlay,
    showLeaveConfirm,
    isLeaving,
    leaveError,
    showEventUpdatedBadge,
    setShowEventUpdatedBadge,
    menuItems,
    handleCtaPress,
    handleOpenChat,
    handleSendInvite,
    handleEdit,
    handleDeletePrompt,
    handleDelete,
    handleDeleteCancel,
    handleCancelRequest,
    handleSubmitReport,
    handleLeaveEvent,
    handleLeaveCancel,
  };
};
