export const componentTokens = {
  button: {
    height: 52,
    radius: 26,
    paddingHorizontal: 32,
  },
  /** Empty-state actions ("Get started") and Profile's signed-out card: a little lower than `button`. */
  emptyStateButton: {
    height: 50,
    radius: 25,
  },
  input: {
    height: 52,
    multilineMinHeight: 140,
    multilineMaxHeight: 240,
    composerMaxHeight: 88,
    composerLineHeight: 20,
    radius: 16,
    pillRadius: 26,
    paddingHorizontal: 20,
    paddingVertical: 12,
  },
  // Six-box sign-in code entry (EmailSignInForm): same height and surface as inputs.
  codeInput: {
    cellHeight: 56,
    cellRadius: 16,
    cellGap: 8,
    activeBorderWidth: 1.5,
    fontSize: 22,
  },
  checkbox: {
    size: 18,
    radius: 6,
    tickSize: 15,
  },
  iconButton: {
    sm: 32,
    md: 44,
    iconSm: 18,
    iconMd: 24,
    compactHitSlop: 18,
  },
  avatar: {
    sm: 32,
    md: 40,
    lg: 52,
  },
  ageRange: { thumbSize: 30, trackHeight: 6, labelWidth: 40 },
  actionToast: {
    iosIntensity: 65,
    androidBlurSigmaDp: 12.5,
  },
  overlay: {
    backdrop: 'rgba(0, 0, 0, 0.4)',
    closeButtonBackground: 'rgba(120, 120, 128, 0.16)',
    destructiveProgressFill: 'rgba(0, 0, 0, 0.18)',
    /** Centred sheet descriptions stay narrower than the sheet, like EmptyState's (280). */
    descriptionMaxWidth: 300,
  },
  countBadge: {
    size: 28,
    paddingHorizontal: 8,
    fontSize: 13,
  },
  segmentedControl: {
    gap: 5,
    tabGap: 4,
    tabPaddingVertical: 8,
    tabPaddingHorizontal: 10,
  },
  eventList: {
    itemSeparatorHeight: 14,
    sectionSeparatorHeight: 22,
    topPadding: 24,
  },
} as const;
