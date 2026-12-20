import 'react-native-gesture-handler';

import { useCallback, useEffect } from 'react';

import { StyleSheet } from 'react-native';

import {
  Inter_400Regular,
  Inter_500Medium,
  Inter_600SemiBold,
  Inter_700Bold,
  useFonts,
} from '@expo-google-fonts/inter';
import * as SplashScreen from 'expo-splash-screen';
import { StatusBar } from 'expo-status-bar';
import { GestureHandlerRootView } from 'react-native-gesture-handler';
import { KeyboardProvider } from 'react-native-keyboard-controller';
import { SafeAreaProvider, initialWindowMetrics } from 'react-native-safe-area-context';

import { AuthProvider } from '@context/AuthContext';
import { BloomProvider } from '@context/BloomContext';
import { ChatProvider } from '@context/ChatContext';
import { CoversProvider } from '@context/CoversContext';
import { EventsProvider } from '@context/EventsContext';
import { NotificationsProvider } from '@context/NotificationsContext';
import { PushProvider } from '@context/PushContext';
import { usePlanLinkCapture } from '@hooks/usePlanLinks';
import AppNavigator from '@navigation/AppNavigator';
import { completeEventCreation } from '@navigation/completeEventCreation';
import { navigationRef, resetToLogin } from '@navigation/navigationRef';
import { initializeAnalytics } from '@services/analytics';
import { initSentry, wrapWithSentry } from '@services/sentry';
import { colors } from '@theme/colors';

initSentry();

// Prevent native splash from auto-hiding before fonts load
SplashScreen.preventAutoHideAsync();

const App = () => {
  // Capture incoming plan links before font loading gates the navigator mount.
  usePlanLinkCapture();

  const [fontsLoaded] = useFonts({
    Inter_400Regular,
    Inter_500Medium,
    Inter_600SemiBold,
    Inter_700Bold,
  });

  useEffect(() => {
    initializeAnalytics().catch(() => undefined);
  }, []);

  const handleGuestEventSubmitted = useCallback((createdEventId: string) => {
    if (navigationRef.isReady()) {
      void completeEventCreation(navigationRef, navigationRef.getRootState(), createdEventId);
    }
  }, []);

  const handleSessionExpired = useCallback(() => {
    resetToLogin();
  }, []);

  if (!fontsLoaded) {
    return null;
  }

  return (
    <GestureHandlerRootView style={styles.root}>
      <KeyboardProvider>
        <SafeAreaProvider initialMetrics={initialWindowMetrics}>
          <StatusBar style="dark" />
          <BloomProvider>
            <AuthProvider onSessionExpired={handleSessionExpired}>
              <CoversProvider>
                <ChatProvider>
                  <NotificationsProvider>
                    <PushProvider>
                      <EventsProvider onGuestEventSubmitted={handleGuestEventSubmitted}>
                        <AppNavigator />
                      </EventsProvider>
                    </PushProvider>
                  </NotificationsProvider>
                </ChatProvider>
              </CoversProvider>
            </AuthProvider>
          </BloomProvider>
        </SafeAreaProvider>
      </KeyboardProvider>
    </GestureHandlerRootView>
  );
};

const styles = StyleSheet.create({
  root: {
    flex: 1,
    backgroundColor: colors.background,
  },
});

export default wrapWithSentry(App);
