/* eslint-disable react-hooks/immutability -- Reanimated badge animation mutates shared values from effects and gesture handlers. */
import { useCallback, useEffect, useRef, useState } from 'react';

import { PanResponder, StyleSheet, Text } from 'react-native';

import Animated, {
  cancelAnimation,
  runOnJS,
  useAnimatedStyle,
  useReducedMotion,
  useSharedValue,
  withSpring,
  withTiming,
} from 'react-native-reanimated';

import ScalePressable from '@components/ScalePressable';
import ActionToastSurface from '@components/ui/ActionToastSurface';
import { colors, radii, spacing, typography, Springs } from '@theme/index';

const BADGE_HOLD_MS = 3000;
// A toast with an action stays long enough to read the prompt and reach it.
const BADGE_ACTION_HOLD_MS = 6000;
const FADE_MS = 180;

export type EventActionBadgeAction = {
  label: string;
  onPress: () => void;
  testID?: string;
};

type EventActionBadgeProps = {
  visible: boolean;
  label: string;
  /** Secondary line under the label; shown with an action. */
  detail?: string;
  /** Optional button inside the toast surface. Pressing it dismisses the toast. */
  action?: EventActionBadgeAction;
  topOffset?: number;
  onHidden?: () => void;
};

const EventActionBadgeBody = ({
  visible,
  label,
  detail,
  action,
  topOffset = 59,
  onHidden,
}: EventActionBadgeProps) => {
  const translateY = useSharedValue(-80);
  const opacity = useSharedValue(0);
  const reducedMotion = useReducedMotion();
  const [isRendered, setIsRendered] = useState(true);
  const mounted = useRef(true);
  const holdTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const onHiddenRef = useRef<EventActionBadgeProps['onHidden']>(onHidden);
  // Read when the hold starts, so an action arriving mid-entry never restarts it.
  const holdMsRef = useRef(BADGE_HOLD_MS);

  useEffect(() => {
    holdMsRef.current = action ? BADGE_ACTION_HOLD_MS : BADGE_HOLD_MS;
  }, [action]);

  useEffect(() => {
    onHiddenRef.current = onHidden;
  }, [onHidden]);

  const finish = useCallback(() => {
    if (!mounted.current) return;
    mounted.current = false;
    setIsRendered(false);
    onHiddenRef.current?.();
  }, []);

  const dismiss = useCallback(() => {
    if (holdTimer.current) clearTimeout(holdTimer.current);
    cancelAnimation(translateY);
    cancelAnimation(opacity);
    opacity.value = withTiming(0, { duration: FADE_MS });
    const exitTarget = reducedMotion ? 0 : -80;
    translateY.value = withTiming(exitTarget, { duration: FADE_MS }, (completed) => {
      if (completed) {
        runOnJS(finish)();
      }
    });
  }, [finish, opacity, reducedMotion, translateY]);

  const holdThenDismiss = useCallback(() => {
    if (!mounted.current) return;
    if (holdTimer.current) clearTimeout(holdTimer.current);
    holdTimer.current = setTimeout(dismiss, holdMsRef.current);
  }, [dismiss]);

  const panResponder = useRef(
    PanResponder.create({
      onMoveShouldSetPanResponder: (_, gestureState) => gestureState.dy < -8,
      onPanResponderRelease: (_, gestureState) => {
        if (gestureState.dy < -20 || gestureState.vy < -0.5) {
          dismiss();
        }
      },
    }),
  ).current;

  useEffect(() => {
    mounted.current = true;
    cancelAnimation(translateY);
    cancelAnimation(opacity);

    if (!visible) {
      setIsRendered(false);
      translateY.value = -80;
      opacity.value = 0;
      return;
    }

    setIsRendered(true);
    translateY.value = -80;
    opacity.value = 0;

    if (reducedMotion) {
      translateY.value = 0;
      opacity.value = withTiming(1, { duration: FADE_MS }, (finished) => {
        if (finished) runOnJS(holdThenDismiss)();
      });
    } else {
      opacity.value = withTiming(1, { duration: FADE_MS });
      translateY.value = withSpring(0, Springs.bouncyUp, (finished) => {
        if (finished) runOnJS(holdThenDismiss)();
      });
    }

    return () => {
      mounted.current = false;
      if (holdTimer.current) clearTimeout(holdTimer.current);
      cancelAnimation(translateY);
      cancelAnimation(opacity);
    };
  }, [holdThenDismiss, opacity, reducedMotion, translateY, visible]);

  const badgeStyle = useAnimatedStyle(() => ({
    opacity: opacity.value,
    transform: [{ translateY: translateY.value }],
  }));

  if (!isRendered) {
    return null;
  }

  return (
    <Animated.View
      style={[styles.badge, { top: topOffset }, badgeStyle]}
      {...panResponder.panHandlers}
    >
      <ActionToastSurface style={styles.surface} testID="action-toast-surface">
        {/* Everything stays inside the native surface so Android's backdrop
            capture excludes the whole toast (see ActionToastSurface). */}
        <Text style={styles.badgeText}>{label}</Text>
        {action && detail ? <Text style={styles.detailText}>{detail}</Text> : null}
        {action ? (
          <ScalePressable
            onPress={() => {
              dismiss();
              action.onPress();
            }}
            accessibilityRole="button"
            accessibilityLabel={action.label}
            pressableStyle={styles.actionPressable}
            style={styles.actionButton}
            testID={action.testID}
          >
            <Text style={styles.actionText}>{action.label}</Text>
          </ScalePressable>
        ) : null}
      </ActionToastSurface>
    </Animated.View>
  );
};

const styles = StyleSheet.create({
  badge: {
    position: 'absolute',
    alignSelf: 'center',
    zIndex: 20,
    maxWidth: '92%',
    borderRadius: 16,
    borderCurve: 'continuous',
    flexDirection: 'row',
    alignItems: 'center',
  },
  surface: {
    flexShrink: 1,
    paddingVertical: 12,
    paddingHorizontal: 16,
    borderRadius: 16,
    borderCurve: 'continuous',
    overflow: 'hidden',
  },
  badgeText: {
    color: colors.selectedTextOnDark,
    fontSize: 15,
    lineHeight: 20,
    fontFamily: typography.fontFamilyMedium,
    letterSpacing: -0.3,
    includeFontPadding: false,
  },
  detailText: {
    marginTop: spacing.xs,
    color: colors.selectedTextMutedOnDark,
    fontSize: 13,
    lineHeight: 18,
    fontFamily: typography.fontFamilyRegular,
    letterSpacing: -0.08,
    includeFontPadding: false,
  },
  actionPressable: {
    marginTop: spacing.sm,
    alignSelf: 'flex-start',
  },
  actionButton: {
    minHeight: 32,
    paddingHorizontal: spacing.md,
    borderRadius: radii.pill,
    backgroundColor: colors.background,
    justifyContent: 'center',
  },
  actionText: {
    color: colors.text,
    fontSize: 14,
    lineHeight: 18,
    fontFamily: typography.fontFamilyMedium,
    letterSpacing: -0.2,
    includeFontPadding: false,
  },
});

// Mount the native view before its entry effect starts. Starting the clock in
// the same effect that requests a mount can lose the whole entry under JS load.
const EventActionBadge = (props: EventActionBadgeProps) =>
  props.visible ? <EventActionBadgeBody {...props} /> : null;

export default EventActionBadge;
