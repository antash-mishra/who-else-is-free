import { Pressable, StyleSheet, Text, View } from 'react-native';

import { ClipboardPasteButton } from 'expo-clipboard';

import BottomSheetModal from '@components/BottomSheetModal';
import promptStyles from '@components/EventActionOverlay.styles';
import { BALANCED_TEXT_PROPS } from '@constants/display';
import { triggerHaptic } from '@services/haptics';
import { colors, componentTokens } from '@theme/index';

import type { PasteEventPayload } from 'expo-clipboard';

export const CLIPBOARD_PLAN_TITLE = 'Open the plan you were looking at?';
export const CLIPBOARD_PLAN_DESCRIPTION =
  'Tap Paste to open the plan you copied on weifapp.com before installing weif.';

// Links arrive as URLs (Safari) or as plain text.
const ACCEPTED_CONTENT_TYPES: ('url' | 'plain-text')[] = ['url', 'plain-text'];

export interface ClipboardPlanSheetProps {
  visible: boolean;
  /** The system Paste button was tapped; the sheet closes. */
  onPaste: (data: PasteEventPayload) => void;
  /** Not now, backdrop tap or swipe down. */
  onDismiss: () => void;
  /** Fires once the sheet has finished closing. */
  onClosed: () => void;
}

/**
 * First-launch offer on iOS to open the plan the person copied on the web
 * page. The primary action is the system Paste button (UIPasteControl), which
 * reads the clipboard without the "Allow Paste" alert. Its label and icon are
 * fixed by iOS; only colours, corner style and size can match our primary
 * button. Mount only on iOS 16+ (`Clipboard.isPasteButtonAvailable`).
 */
const ClipboardPlanSheet = ({ visible, onPaste, onDismiss, onClosed }: ClipboardPlanSheetProps) => (
  <BottomSheetModal
    visible={visible}
    onClose={onDismiss}
    onClosed={onClosed}
    testID="clipboard-plan-sheet"
  >
    <View style={promptStyles.prompt}>
      <View style={promptStyles.promptHeader}>
        <Text style={[promptStyles.promptTitle, styles.centered]}>{CLIPBOARD_PLAN_TITLE}</Text>
        <Text {...BALANCED_TEXT_PROPS} style={[promptStyles.promptDescription, styles.centered]}>
          {CLIPBOARD_PLAN_DESCRIPTION}
        </Text>
      </View>
      <View style={promptStyles.promptButtons}>
        <ClipboardPasteButton
          testID="clipboard-plan-paste"
          onPress={onPaste}
          acceptedContentTypes={ACCEPTED_CONTENT_TYPES}
          backgroundColor={colors.primaryButtonBackground}
          foregroundColor={colors.buttonText}
          cornerStyle="capsule"
          displayMode="iconAndLabel"
          style={styles.pasteButton}
        />
        <Pressable
          accessibilityRole="button"
          testID="clipboard-plan-not-now"
          onPress={() => {
            triggerHaptic('light');
            onDismiss();
          }}
          style={({ pressed }) => [
            promptStyles.secondaryButton,
            pressed && promptStyles.secondaryButtonPressed,
          ]}
        >
          <Text style={promptStyles.secondaryLabel}>Not now</Text>
        </Pressable>
      </View>
    </View>
  </BottomSheetModal>
);

const styles = StyleSheet.create({
  centered: {
    textAlign: 'center',
  },
  // UIPasteControl draws nothing without an explicit size.
  pasteButton: {
    alignSelf: 'stretch',
    height: componentTokens.button.height,
  },
});

export default ClipboardPlanSheet;
