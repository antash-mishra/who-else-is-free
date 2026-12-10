import { useCallback, useEffect, useMemo, useState } from 'react';

import { InteractionManager, StyleSheet, Text, useWindowDimensions, View } from 'react-native';

import { BottomTabNavigationProp } from '@react-navigation/bottom-tabs';
import {
  useNavigation,
  CompositeNavigationProp,
  RouteProp,
  useRoute,
  useIsFocused,
} from '@react-navigation/native';
import { NativeStackNavigationProp } from '@react-navigation/native-stack';
import { useSafeAreaInsets } from 'react-native-safe-area-context';

import AnimatedPager from '@components/AnimatedPager';
import ConfettiOverlay from '@components/ConfettiOverlay';
import EmptyState from '@components/EmptyState';
import EventActionBadge from '@components/EventActionBadge';
import { EventItemProps } from '@components/EventCard';
import { EventListLoadState, EventListPage, buildEventSections } from '@components/events';
import FullPageEmptyState, { emptyStateCenteredTop } from '@components/FullPageEmptyState';
import ScreenContainer from '@components/ScreenContainer';
import SegmentedControl, { SegmentedOption } from '@components/SegmentedControl';
import SignInSheet from '@components/auth/SignInSheet';
import { useAuth } from '@context/AuthContext';
import { useChat } from '@context/ChatContext';
import { useEvents } from '@context/EventsContext';
import { useSharePlan } from '@hooks/useSharePlan';
import { useTabbedPages } from '@hooks/useTabbedPages';
import { RootStackParamList, RootTabParamList } from '@navigation/types';
import { getEventAnalyticsParams } from '@services/analytics';
import { colors, spacing, typography } from '@theme/index';

type MyEventsNavigation = CompositeNavigationProp<
  BottomTabNavigationProp<RootTabParamList, 'MyEvents'>,
  NativeStackNavigationProp<RootStackParamList>
>;

type MyEventsRoute = RouteProp<RootTabParamList, 'MyEvents'>;

// Match the shared empty-state illustration height (245) used by Discover,
// Messages, and Past Events; width preserves the artwork's 1032x980 aspect.
const MY_EVENTS_EMPTY_IMAGE_WIDTH = 258;
const MY_EVENTS_EMPTY_IMAGE_HEIGHT = 245;

const MyEventsScreen = () => {
  const navigation = useNavigation<MyEventsNavigation>();
  const route = useRoute<MyEventsRoute>();
  const isFocused = useIsFocused();
  const {
    events,
    userEvents,
    requestedEvents,
    isLoading,
    error,
    refreshEvents,
    refreshRequestedEvents,
  } = useEvents();
  const { conversations } = useChat();
  const { user } = useAuth();
  const insets = useSafeAreaInsets();
  const { height: windowHeight } = useWindowDimensions();
  const emptyStateTopPadding = emptyStateCenteredTop(windowHeight, MY_EVENTS_EMPTY_IMAGE_HEIGHT);
  const [headerHeight, setHeaderHeight] = useState(0);
  const [isRefreshing, setIsRefreshing] = useState(false);
  const [isRequestedRefreshing, setIsRequestedRefreshing] = useState(false);
  const [hasLoadedOnce, setHasLoadedOnce] = useState(events.length > 0);
  const [showEventCreatedBadge, setShowEventCreatedBadge] = useState(false);
  const [createdEventId, setCreatedEventId] = useState<string | null>(null);
  const { sharePlan, shareError, clearShareError } = useSharePlan();
  // Separate from the toast: the confetti runs to its own end, not the toast's.
  const [showCreatedConfetti, setShowCreatedConfetti] = useState(false);
  const [showEventDeletedBadge, setShowEventDeletedBadge] = useState(false);

  useEffect(() => {
    if (!isFocused || !route.params?.showEventCreatedBadge) return;
    const nextCreatedEventId = route.params.createdEventId ?? null;
    const task = InteractionManager.runAfterInteractions(() => {
      setCreatedEventId(nextCreatedEventId);
      setShowEventCreatedBadge(true);
      setShowCreatedConfetti(true);
      navigation.setParams({ showEventCreatedBadge: false, createdEventId: undefined });
    });
    return () => task.cancel();
  }, [isFocused, navigation, route.params?.showEventCreatedBadge, route.params?.createdEventId]);

  // The host is offered sharing only once the new plan is in their list.
  const createdEvent = useMemo(
    () => (createdEventId ? userEvents.find((event) => event.id === createdEventId) : undefined),
    [createdEventId, userEvents],
  );
  const createdBadgeAction = useMemo(
    () =>
      createdEvent
        ? {
            label: 'Share',
            accessibilityLabel: 'Share with friends',
            testID: 'plan-created-share-button',
            onPress: () => {
              void sharePlan(
                {
                  id: createdEvent.id,
                  title: createdEvent.title,
                  scheduledAt: createdEvent.scheduledAt,
                  eventDate: createdEvent.eventDate,
                  time: createdEvent.time,
                  isParticipant: true,
                  analyticsParams: getEventAnalyticsParams({
                    groupType: createdEvent.groupType,
                    gender: createdEvent.gender,
                    minAge: createdEvent.minAge,
                    maxAge: createdEvent.maxAge,
                    scheduledAt: createdEvent.scheduledAt,
                  }),
                },
                { entry: 'post_create' },
              );
            },
          }
        : undefined,
    [createdEvent, sharePlan],
  );

  useEffect(() => {
    if (!route.params?.showEventDeletedBadge) return;
    const task = InteractionManager.runAfterInteractions(() => setShowEventDeletedBadge(true));
    return () => task.cancel();
  }, [route.params?.showEventDeletedBadge]);

  useEffect(() => {
    if (!isLoading && events.length > 0 && !hasLoadedOnce) {
      // eslint-disable-next-line react-hooks/set-state-in-effect -- Match Discover's initial-load guard so cached content stays visible during refreshes.
      setHasLoadedOnce(true);
    }
  }, [events.length, hasLoadedOnce, isLoading]);

  const joinedEventIds = useMemo(() => {
    if (!user) return new Set<string>();
    const ids = new Set<string>();
    conversations.forEach((c) => {
      if (c.eventId && c.createdBy !== user.id) ids.add(String(c.eventId));
    });
    return ids;
  }, [conversations, user]);

  const joinedEvents = useMemo(() => {
    if (!joinedEventIds.size) return [];
    return events.filter((e) => joinedEventIds.has(e.id));
  }, [events, joinedEventIds]);

  const hostingSections = useMemo(
    () => buildEventSections(userEvents, () => 'Hosting'),
    [userEvents],
  );
  const joinedSections = useMemo(
    () => buildEventSections(joinedEvents, () => 'Joined'),
    [joinedEvents],
  );
  const requestedSections = useMemo(
    () => buildEventSections(requestedEvents, () => 'Pending'),
    [requestedEvents],
  );

  const counts = useMemo(
    () => ({
      hosting: userEvents.length,
      joined: joinedEvents.length,
      requested: requestedEvents.length,
    }),
    [userEvents.length, joinedEvents.length, requestedEvents.length],
  );

  const filterOptions: SegmentedOption[] = useMemo(
    () => [
      { label: 'Hosting', value: 'hosting', count: counts.hosting },
      { label: 'Joined', value: 'joined', count: counts.joined },
      { label: 'Requests', value: 'requested', count: counts.requested },
    ],
    [counts.hosting, counts.joined, counts.requested],
  );

  const { index: selectedPage, pagerProps, tabsProps } = useTabbedPages(filterOptions, 'hosting');

  const handleRefresh = useCallback(() => {
    if (selectedPage === 2) {
      setIsRequestedRefreshing(true);
      Promise.all([refreshEvents(), refreshRequestedEvents()])
        .catch(() => undefined)
        .finally(() => setIsRequestedRefreshing(false));
      return;
    }
    setIsRefreshing(true);
    refreshEvents()
      .catch(() => undefined)
      .finally(() => setIsRefreshing(false));
  }, [refreshEvents, refreshRequestedEvents, selectedPage]);

  const handleEventPress = useCallback(
    (item: EventItemProps) => {
      navigation.navigate('EventDetails', {
        eventId: item.id,
        origin: 'MyEvents',
      });
    },
    [navigation],
  );

  const [signInVisible, setSignInVisible] = useState(false);
  const showInitialLoading = isLoading && events.length === 0 && !hasLoadedOnce;
  const showLoadError = !!error && !isLoading && events.length === 0;

  if (!user) {
    return (
      <View style={styles.root}>
        <ScreenContainer edges={['bottom']}>
          <View
            style={[styles.headerSpacing, { paddingTop: insets.top + (spacing.lg - spacing.md) }]}
          >
            <Text style={styles.headerTitle}>My plans</Text>
          </View>
        </ScreenContainer>
        <FullPageEmptyState visible imageHeight={MY_EVENTS_EMPTY_IMAGE_HEIGHT} centered hasAction>
          <EmptyState
            title="Your plans are waiting"
            description="Get started to create or join plans."
            actionLabel="Get started"
            onActionPress={() => setSignInVisible(true)}
            imageSource={require('@assets/empty-state/my-events.png')}
            imageWidth={MY_EVENTS_EMPTY_IMAGE_WIDTH}
            imageHeight={MY_EVENTS_EMPTY_IMAGE_HEIGHT}
          />
        </FullPageEmptyState>
        <SignInSheet visible={signInVisible} onClose={() => setSignInVisible(false)} />
      </View>
    );
  }

  return (
    <View style={styles.root}>
      <ScreenContainer edges={['bottom']}>
        <View style={styles.content}>
          {showInitialLoading ? (
            <EventListLoadState status="loading" topPadding={headerHeight} />
          ) : showLoadError ? (
            <EventListLoadState
              status="error"
              errorMessage={error}
              onRetry={handleRefresh}
              topPadding={headerHeight}
            />
          ) : (
            <AnimatedPager {...pagerProps} style={styles.pager} isActive={isFocused}>
              <EventListPage
                sections={hostingSections}
                onEventPress={handleEventPress}
                headerPaddingTop={headerHeight}
                bottomInset={insets.bottom}
                emptyStateTopPadding={emptyStateTopPadding}
                emptyState={
                  <EmptyState
                    title="No plans hosted"
                    description="Your hosted plans will appear here."
                    imageSource={require('@assets/empty-state/my-events.png')}
                    imageWidth={MY_EVENTS_EMPTY_IMAGE_WIDTH}
                    imageHeight={MY_EVENTS_EMPTY_IMAGE_HEIGHT}
                  />
                }
                refreshing={selectedPage === 0 ? isRefreshing : false}
                onRefresh={handleRefresh}
              />
              <EventListPage
                sections={joinedSections}
                onEventPress={handleEventPress}
                headerPaddingTop={headerHeight}
                bottomInset={insets.bottom}
                emptyStateTopPadding={emptyStateTopPadding}
                emptyState={
                  <EmptyState
                    title="No plans joined"
                    description="Your joined plans will appear here."
                    imageSource={require('@assets/empty-state/my-events.png')}
                    imageWidth={MY_EVENTS_EMPTY_IMAGE_WIDTH}
                    imageHeight={MY_EVENTS_EMPTY_IMAGE_HEIGHT}
                  />
                }
                refreshing={selectedPage === 1 ? isRefreshing : false}
                onRefresh={handleRefresh}
              />
              <EventListPage
                sections={requestedSections}
                onEventPress={handleEventPress}
                headerPaddingTop={headerHeight}
                bottomInset={insets.bottom}
                emptyStateTopPadding={emptyStateTopPadding}
                emptyState={
                  <EmptyState
                    title="No requests"
                    description="Your join requests will appear here."
                    imageSource={require('@assets/empty-state/my-events.png')}
                    imageWidth={MY_EVENTS_EMPTY_IMAGE_WIDTH}
                    imageHeight={MY_EVENTS_EMPTY_IMAGE_HEIGHT}
                  />
                }
                refreshing={isRequestedRefreshing}
                onRefresh={handleRefresh}
              />
            </AnimatedPager>
          )}

          {/* Floating blurred header */}
          <View
            style={[styles.floatingHeader, { paddingTop: insets.top }]}
            onLayout={(e) => setHeaderHeight(e.nativeEvent.layout.height)}
          >
            <View style={styles.headerSpacing}>
              <Text style={styles.headerTitle}>My plans</Text>
            </View>
            <View style={styles.filterRow}>
              <SegmentedControl {...tabsProps} />
            </View>
          </View>

          <EventActionBadge
            visible={showEventCreatedBadge}
            label="Plan created"
            detail="Invite friends who might want to come."
            action={createdBadgeAction}
            onHidden={() => {
              setShowEventCreatedBadge(false);
              setCreatedEventId(null);
              navigation.setParams({ showEventCreatedBadge: false, createdEventId: undefined });
            }}
          />
          <EventActionBadge
            visible={shareError != null}
            label={shareError ?? ''}
            onHidden={clearShareError}
          />
          <EventActionBadge
            visible={showEventDeletedBadge}
            label="Plan deleted"
            onHidden={() => {
              setShowEventDeletedBadge(false);
              navigation.setParams({ showEventDeletedBadge: false });
            }}
          />
        </View>
      </ScreenContainer>
      <ConfettiOverlay
        active={showCreatedConfetti}
        onFinished={() => setShowCreatedConfetti(false)}
      />
    </View>
  );
};

const styles = StyleSheet.create({
  root: {
    flex: 1,
  },
  floatingHeader: {
    position: 'absolute',
    top: 0,
    left: -spacing.md,
    right: -spacing.md,
    zIndex: 10,
    paddingHorizontal: spacing.md,
    backgroundColor: colors.background,
  },
  pager: {
    flex: 1,
    marginHorizontal: -spacing.md,
  },
  headerSpacing: {
    paddingTop: spacing.lg - spacing.md,
    paddingBottom: 24,
  },
  content: {
    flex: 1,
  },
  headerTitle: {
    fontSize: typography.header,
    fontFamily: typography.fontFamilySemiBold,
    color: colors.text,
    lineHeight: typography.lineHeight,
    letterSpacing: typography.letterSpacing,
  },
  filterRow: {
    marginBottom: spacing.md,
  },
});

export default MyEventsScreen;
