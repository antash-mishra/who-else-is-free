import type { TextProps } from 'react-native';

/** Separator for compact, non-sentence metadata values. */
export const EVENT_INFO_SEPARATOR = ' · ';

/** Separator used only by the Event Details plan-information rows. */
export const EVENT_DETAILS_INFO_SEPARATOR = EVENT_INFO_SEPARATOR;

/**
 * Line breaking for short centred copy (sheet and empty-state descriptions), so a
 * sentence never ends on one stranded word: iOS pushes a word down to avoid an
 * orphan, Android evens out the line lengths. Both adapt to screen width and the
 * person's text size, which hand-placed line breaks in the copy cannot.
 */
export const BALANCED_TEXT_PROPS = {
  lineBreakStrategyIOS: 'push-out',
  textBreakStrategy: 'balanced',
} as const satisfies Pick<TextProps, 'lineBreakStrategyIOS' | 'textBreakStrategy'>;
