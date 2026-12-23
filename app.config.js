export default {
  expo: {
    name: 'weif',
    slug: 'who-else-is-free',
    // Also the EAS Update runtime: bump it with every native change. Store
    // builds start at 1.0.0 on the `production` update channel, which keeps
    // them apart from earlier preview builds (runtimes 1.0.0 to 1.0.2).
    // 1.1.0 turns on R8 for release builds (a native change).
    // 1.2.0 adds plan links (scheme, associated domains, app-link intent
    // filter) and the install-referrer module.
    // 1.2.1 has no native change; it releases the push-tap and text cursor fixes.
    version: '1.2.1',
    orientation: 'portrait',
    // Custom scheme for plan links (weif://p/{code}). The https links on
    // weifapp.com/p/* are the shared form; see associatedDomains and the
    // Android intent filter below. All three are native and need a store build.
    scheme: 'weif',
    icon: './assets/weif/icon.png',
    userInterfaceStyle: 'light',
    newArchEnabled: true,
    splash: {
      image: './assets/weif/splash-logo-white.png',
      resizeMode: 'contain',
      backgroundColor: '#000000',
    },
    ios: {
      supportsTablet: true,
      bundleIdentifier: 'com.whoelseisfree.app',
      googleServicesFile: process.env.GOOGLE_SERVICE_INFO_PLIST || './GoogleService-Info.plist',
      usesAppleSignIn: true,
      // Universal links: weifapp.com serves the apple-app-site-association file
      // that hands /p/* plan links to the app.
      associatedDomains: ['applinks:weifapp.com'],
      entitlements: {
        'aps-environment': 'development',
      },
      infoPlist: {
        ITSAppUsesNonExemptEncryption: false,
        UIBackgroundModes: ['remote-notification'],
        NSLocationWhenInUseUsageDescription: 'We use your location to show nearby events first.',
      },
    },
    android: {
      package: 'com.whoelseisfree.app',
      googleServicesFile: process.env.GOOGLE_SERVICES_JSON || './google-services.json',
      adaptiveIcon: {
        foregroundImage: './assets/weif/adaptive-icon.png',
        backgroundColor: '#ffffff',
      },
      edgeToEdgeEnabled: true,
      predictiveBackGestureEnabled: false,
      softwareKeyboardLayoutMode: 'pan',
      permissions: ['ACCESS_COARSE_LOCATION', 'ACCESS_FINE_LOCATION'],
      // Verified app links for shared plans (weifapp.com/p/{code}); the site
      // serves /.well-known/assetlinks.json with the release signing key.
      intentFilters: [
        {
          action: 'VIEW',
          autoVerify: true,
          data: [{ scheme: 'https', host: 'weifapp.com', pathPrefix: '/p/' }],
          category: ['BROWSABLE', 'DEFAULT'],
        },
      ],
      // Firebase Analytics merges the advertising-ID permission and the Privacy
      // Sandbox ad ID/attribution permissions into the manifest; weif shows no
      // ads, so strip them (see firebase.json).
      // expo-image-picker adds camera and microphone access and the template
      // adds draw-over-apps, but weif only opens the photo library, so the Play
      // listing should not ask for them. The storage permissions stay: the
      // picker requests both on Android 12 and lower.
      blockedPermissions: [
        'com.google.android.gms.permission.AD_ID',
        'android.permission.ACCESS_ADSERVICES_AD_ID',
        'android.permission.ACCESS_ADSERVICES_ATTRIBUTION',
        'android.permission.CAMERA',
        'android.permission.RECORD_AUDIO',
        'android.permission.SYSTEM_ALERT_WINDOW',
      ],
    },
    androidNavigationBar: {
      // Preserve the original appearance outside onboarding. The focused
      // onboarding route disables contrast through the SystemNavigation module.
      enforceContrast: true,
    },

    plugins: [
      './plugins/withModularHeaders',
      './plugins/withAnalyticsWithoutAdId',
      [
        'expo-splash-screen',
        {
          backgroundColor: '#000000',
          image: './assets/weif/splash-logo-white.png',
          imageWidth: 184,
          resizeMode: 'contain',
          dark: {
            backgroundColor: '#000000',
            image: './assets/weif/splash-logo-white.png',
            imageWidth: 184,
          },
        },
      ],
      'expo-font',
      [
        '@react-native-google-signin/google-signin',
        {
          iosUrlScheme: 'com.googleusercontent.apps.413387391765-hlhfet7m38q2m38dnj10gpkhpmtj9g3v',
          iosClientId: '413387391765-hlhfet7m38q2m38dnj10gpkhpmtj9g3v.apps.googleusercontent.com',
        },
      ],
      'expo-apple-authentication',
      'expo-secure-store',
      [
        'expo-location',
        {
          locationWhenInUsePermission: 'We use your location to show nearby events first.',
        },
      ],
      '@react-native-firebase/app',
      '@react-native-firebase/messaging',
      [
        '@sentry/react-native/expo',
        {
          organization: 'corrodedlabs',
          project: 'weif-app',
        },
      ],
      './plugins/withNotificationIcon',
      [
        // R8 shrinks and obfuscates release code (Play flagged 1.0.0's DEX
        // as unoptimized). Resource shrinking stays off: React Native loads
        // bundled images by name, which the resource shrinker cannot see.
        'expo-build-properties',
        {
          android: {
            enableMinifyInReleaseBuilds: true,
            // Without these, the R8 build crashed opening a stack screen from
            // a tab (Profile → Privacy policy): expo-blur's BlurView fell back
            // to a destroyed RenderScript context ("Calling RS with no Context
            // active"). Keeping the blur, screens and RN view classes as built
            // fixed it on a Galaxy A56; the exact class was not isolated.
            extraProguardRules: [
              '-keep class eightbitlab.com.blurview.** { *; }',
              '-keep class expo.modules.blur.** { *; }',
              '-keep class com.swmansion.rnscreens.** { *; }',
              '-keep class com.facebook.react.views.view.** { *; }',
              // Play Install Referrer binds to the Play Store's AIDL service
              // (modules/install-referrer); keep it intact under R8.
              '-keep class com.android.installreferrer.** { *; }',
              '-keep class com.google.android.finsky.externalreferrer.** { *; }',
            ].join('\n'),
          },
        },
      ],
    ],
    extra: {
      eas: {
        projectId: 'c20e8e63-1fc3-4f22-aca0-f6d4d2fae80e',
      },
    },
    runtimeVersion: {
      policy: 'appVersion',
    },
    updates: {
      url: 'https://u.expo.dev/c20e8e63-1fc3-4f22-aca0-f6d4d2fae80e',
    },
  },
};
