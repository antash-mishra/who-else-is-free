import { StyleSheet } from 'react-native';

import { colors, componentTokens, radii, spacing, typography } from '@theme/index';

const styles = StyleSheet.create({
  prompt: {
    gap: spacing.sm + spacing.xs,
  },
  inputPrompt: {
    flexShrink: 1,
  },
  inputBody: {
    flexGrow: 0,
    flexShrink: 1,
  },
  promptHeader: {
    // Title to description, matching EmptyState's text block.
    gap: 6,
    // Room under the sheet's rounded top, which otherwise sits close above the title.
    // 6 on top of the sheet's own 16, for 22 above the title.
    paddingTop: 6,
  },
  inputViewport: {
    flexShrink: 1,
    borderRadius: radii.xl,
    overflow: 'hidden',
  },
  inviteInput: {
    overflow: 'hidden',
    minHeight: componentTokens.input.multilineMinHeight,
    maxHeight: componentTokens.input.multilineMaxHeight,
    flexShrink: 1,
    borderRadius: radii.xl,
    backgroundColor: colors.inputSurface,
    paddingHorizontal: componentTokens.input.paddingHorizontal - spacing.xs,
    paddingVertical: componentTokens.input.paddingVertical,
    fontSize: typography.body,
    fontFamily: typography.fontFamilyRegular,
    letterSpacing: typography.inputLetterSpacing,
    color: colors.text,
    textAlignVertical: 'top',
  },
  // Title size and line height match EmptyState's; the title is one weight heavier
  // (SemiBold) and the description one size larger (body, 16).
  promptTitle: {
    fontSize: typography.subtitle,
    fontFamily: typography.fontFamilySemiBold,
    color: colors.text,
    lineHeight: typography.subtitleLineHeight,
    letterSpacing: typography.letterSpacing,
    textAlign: 'center',
  },
  promptDescription: {
    fontSize: typography.body,
    fontFamily: typography.fontFamilyRegular,
    color: colors.mutedText,
    lineHeight: typography.body + spacing.xs,
    letterSpacing: typography.letterSpacing,
    textAlign: 'center',
    maxWidth: componentTokens.overlay.descriptionMaxWidth,
    alignSelf: 'center',
  },
  promptError: {
    fontSize: typography.caption,
    fontFamily: typography.fontFamilyRegular,
    color: colors.error,
    lineHeight: typography.caption + spacing.xs,
    letterSpacing: typography.letterSpacing,
  },
  sendButton: {
    flexShrink: 0,
    backgroundColor: colors.primaryButtonBackground,
    borderRadius: radii.pill,
    borderCurve: 'continuous',
    height: componentTokens.button.height,
    alignItems: 'center',
    justifyContent: 'center',
  },
  sendButtonPressed: {
    opacity: 0.7,
  },
  sendLabel: {
    fontSize: typography.body,
    fontFamily: typography.fontFamilyMedium,
    color: colors.buttonText,
    lineHeight: typography.body + spacing.xs,
    letterSpacing: typography.detailLetterSpacing,
  },
  promptButtons: {
    gap: spacing.sm,
    // +4 on top of the prompt's own 12px gap, so the buttons sit 16 below
    // the description. Scoped here because only the confirm sheet uses this row.
    marginTop: spacing.xs,
  },
  secondaryButton: {
    backgroundColor: colors.actionSurface,
    borderRadius: radii.pill,
    borderCurve: 'continuous',
    height: componentTokens.button.height,
    alignItems: 'center',
    justifyContent: 'center',
  },
  secondaryButtonPressed: {
    opacity: 0.7,
  },
  secondaryLabel: {
    fontSize: typography.body,
    fontFamily: typography.fontFamilyMedium,
    color: colors.text,
    lineHeight: typography.body + spacing.xs,
    letterSpacing: typography.detailLetterSpacing,
  },
  primaryButton: {
    backgroundColor: colors.primaryButtonBackground,
    borderRadius: radii.pill,
    borderCurve: 'continuous',
    height: componentTokens.button.height,
    alignItems: 'center',
    justifyContent: 'center',
  },
  primaryButtonPressed: {
    opacity: 0.85,
  },
  primaryButtonDisabled: {
    opacity: 0.6,
  },
  primaryLabel: {
    fontSize: typography.body,
    fontFamily: typography.fontFamilyMedium,
    color: colors.buttonText,
    lineHeight: typography.body + spacing.xs,
    letterSpacing: typography.detailLetterSpacing,
  },
  destructiveButton: {
    backgroundColor: colors.error,
  },
  destructiveLabel: {
    color: colors.buttonText,
  },
  introMessageText: {
    fontSize: typography.body,
    fontFamily: typography.fontFamilyRegular,
    color: colors.text,
    // Was the 30pt heading line height, which spread a multi-line intro far apart.
    lineHeight: typography.bodyLineHeight,
    letterSpacing: typography.letterSpacing,
    textAlign: 'center',
  },
});

export default styles;
