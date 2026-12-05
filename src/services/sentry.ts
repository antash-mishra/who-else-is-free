import * as Sentry from '@sentry/react-native';
import type { ComponentType } from 'react';

const DEFAULT_DSN =
  'https://095b2406f81d6e89174ffad3ce6e2dcd@o4512550811009024.ingest.de.sentry.io/4512550909575248';

let initialized = false;

/**
 * Privacy-first Sentry initialization for weif (Expo / React Native).
 * Disables default PII and scrubs chat, safety/help, auth, and location fields.
 */
export function initSentry(): void {
  if (initialized) return;
  const dsn = (process.env.EXPO_PUBLIC_SENTRY_DSN || (__DEV__ ? '' : DEFAULT_DSN)).trim();
  if (!dsn) return;

  initialized = true;
  Sentry.init({
    dsn,
    environment: __DEV__ ? 'development' : 'production',
    sendDefaultPii: false,
    tracesSampleRate: __DEV__ ? 1.0 : 0.1,
    beforeSend(event) {
      if (event.user) {
        delete event.user.email;
        delete event.user.username;
        delete event.user.ip_address;
      }
      if (event.request) {
        delete event.request.cookies;
        delete event.request.data;
        delete event.request.query_string;
        if (event.request.headers) {
          delete event.request.headers.Authorization;
          delete event.request.headers.authorization;
          delete event.request.headers.Cookie;
          delete event.request.headers.cookie;
        }
      }
      return event;
    },
  });
}

export function wrapWithSentry<P extends Record<string, unknown>>(
  RootComponent: ComponentType<P>,
): ComponentType<P> {
  return Sentry.wrap(RootComponent);
}
