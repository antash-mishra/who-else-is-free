import React from 'react';
import { View, Text, Pressable } from 'react-native';

import { BALANCED_TEXT_PROPS } from '@constants/display';
import { triggerHaptic } from '@services/haptics';

import styles from './EventActionOverlay.styles';
import HoldToConfirmButton from './HoldToConfirmButton';

export type EventActionConfirmProps = {
  title: string;
  headerAlign?: 'left' | 'center';
  description?: string;
  confirmLabel: string;
  cancelLabel: string;
  onConfirm: () => void;
  onCancel: () => void;
  confirmTone?: 'default' | 'destructive';
  holdToConfirm?: boolean;
  isConfirmLoading?: boolean;
  /** Confirm button text while the action runs, e.g. "Leaving plan...". Falls back to `confirmLabel`. */
  confirmLoadingLabel?: string;
  errorMessage?: string | null;
};

const EventActionConfirm: React.FC<EventActionConfirmProps> = ({
  title,
  headerAlign = 'center',
  description,
  confirmLabel,
  cancelLabel,
  onConfirm,
  onCancel,
  confirmTone = 'default',
  holdToConfirm = false,
  isConfirmLoading,
  confirmLoadingLabel,
  errorMessage,
}) => (
  <View style={styles.prompt}>
    <View style={styles.promptHeader}>
      <Text style={[styles.promptTitle, { textAlign: headerAlign }]}>{title}</Text>
      {description ? (
        <Text
          {...BALANCED_TEXT_PROPS}
          style={[
            styles.promptDescription,
            { textAlign: headerAlign },
            headerAlign === 'left' && { alignSelf: 'flex-start' },
          ]}
        >
          {description}
        </Text>
      ) : null}
      {errorMessage ? (
        <Text style={[styles.promptError, { textAlign: headerAlign }]}>{errorMessage}</Text>
      ) : null}
    </View>
    <View style={styles.promptButtons}>
      {holdToConfirm ? (
        <HoldToConfirmButton
          label={confirmLabel}
          onConfirm={onConfirm}
          disabled={isConfirmLoading}
          loadingLabel={confirmLoadingLabel}
        />
      ) : (
        <Pressable
          accessibilityRole="button"
          accessibilityLabel={confirmLabel}
          accessibilityState={{ disabled: !!isConfirmLoading }}
          onPress={
            isConfirmLoading
              ? undefined
              : () => {
                  triggerHaptic(confirmTone === 'destructive' ? 'destructive' : 'submit');
                  onConfirm();
                }
          }
          disabled={isConfirmLoading}
          style={({ pressed }) => [
            styles.primaryButton,
            confirmTone === 'destructive' && styles.destructiveButton,
            pressed && !isConfirmLoading && styles.primaryButtonPressed,
            isConfirmLoading && styles.primaryButtonDisabled,
          ]}
        >
          <Text
            style={[styles.primaryLabel, confirmTone === 'destructive' && styles.destructiveLabel]}
          >
            {isConfirmLoading ? (confirmLoadingLabel ?? confirmLabel) : confirmLabel}
          </Text>
        </Pressable>
      )}
      <Pressable
        accessibilityRole="button"
        onPress={() => {
          triggerHaptic('light');
          onCancel();
        }}
        style={({ pressed }) => [styles.secondaryButton, pressed && styles.secondaryButtonPressed]}
      >
        <Text style={styles.secondaryLabel}>{cancelLabel}</Text>
      </Pressable>
    </View>
  </View>
);

export default EventActionConfirm;
