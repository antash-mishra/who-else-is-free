# Push Tap On A Closed App Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Tapping a push notification while weif is closed opens its screen and stays there.

**Architecture:** A tap is held as one pending push and opened by a hook in `MainTabs`, once Main is mounted, the launch bloom has faded and a session token exists. This is the pattern plan links already use (`planLinks.ts`, `usePendingPlanLinkOpener`).

**Tech Stack:** Expo / React Native, React Navigation, `@react-native-firebase/messaging`, Jest.

**Spec:** none; the findings below are the authority.

## Findings

1. **Chat replaced by Discover.** `PushContext` navigates as soon as `navigationRef.isReady()`, which is already true during the splash. `SplashScreen` stays mounted under the chat and its timer then runs `navigation.reset({ routes: [Main] })`. Reproduced with the real splash, bloom and router: tap at 500 ms or 1500 ms gives `Splash>ChatThread`, then `Main` at 2200 ms. A tap at 4000 ms stays on `Main>ChatThread`. The owner's iPhone video shows the same: the tap with the app running works; the tap after swiping the app closed ends on Discover.
2. **Tap lost when the 24 h access token has expired.** `resolveNotificationAction` uses plain `fetch`, so a 401 is only logged and nothing opens. Reproduced. Firebase hands out `getInitialNotification` once, so the effect re-running with the refreshed token gets `null`.
3. **Cursor moving back one place** is fixed on main by `0f7e8db` (2026-12-22) for the email, intro and report fields. The newest EAS build (Android 1.2.0, 13) is from `4b4022a` (2026-12-14), so it lacks the fix. No other sheet field has the pattern: the description, location and cover search inputs keep their text inside the sheet.

## Global Constraints

- No server, native module or privacy policy changes.
- Never log notification contents.
- Taps while the app is already running keep opening straight away.
- Commits end with `Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>`.

## Review Focus

- Token restored or refreshed after the tap is captured: it still opens, exactly once.
- Tap while signed out or during onboarding: waits, never navigates over onboarding.
- Two taps before launch finishes: the latest wins.
- Offline at launch: Discover stays usable, no crash.
- Join-request push on a closed app: the chat opens, then its Requests sheet.

---

### Task 1: Hold push taps until the launch has finished

**Files:**
- Create: `src/navigation/pendingPush.ts`, `src/hooks/usePendingPushOpener.ts`
- Modify: `src/context/PushContext.tsx` (tap effect), `src/navigation/AppNavigator.tsx` (`MainTabs`)
- Test: `src/hooks/__tests__/usePendingPushOpener.test.tsx`, `src/screens/__tests__/launchPushTap.test.tsx`

**Interfaces:**
- Produces: `queuePush(data: PushData): void`, `takePendingPush(): PushData | null`, `subscribePendingPush(listener: () => void): () => void`, `resetPendingPushForTests(): void`, `usePendingPushOpener(): void`.

- [ ] **Step 1: Write the failing tests**
  - `launchPushTap.test.tsx`: real `SplashScreen`, `BloomProvider` and a `StackRouter` navigator whose Main calls `signalReady` and `usePendingPushOpener`. Deliver a chat tap at 500 ms and at 1500 ms, advance 5 s, and expect routes `['Main', 'ChatThread']`. Use `jest.mock('@react-navigation/native', () => jest.requireActual(...))`, step timers 50 ms per `act`, and make `Animated.timing` finish through `setTimeout`; otherwise the splash never leaves and the test proves nothing. Include a no-tap control that ends on `['Main']`.
  - `usePendingPushOpener.test.tsx`: does nothing before `transitionComplete`; does nothing without a token, then opens once when it arrives; a later token change does not open it again; the latest of two taps wins; a tap while running opens immediately; a rejected `openNotification` is caught.
- [ ] **Step 2: Run them and see them fail:** `npx jest launchPushTap usePendingPushOpener --runInBand --silent`
- [ ] **Step 3: Implement.** `PushContext` only captures: `getInitialNotification` and `onNotificationOpenedApp` call `queuePush`, in an effect that does not depend on `token`; delete the 20 x 150 ms retry loop. The hook takes the pending push when `transitionComplete && token`, calls `openNotification`, then `refreshUnreadCount`. Call it in `MainTabs` beside `usePendingPlanLinkOpener`.
- [ ] **Step 4: Run them and see them pass**, with `npx jest PushContext pushRouting usePlanLinks SplashScreen --runInBand --silent`.
- [ ] **Step 5: Commit** `fix(push): open a tapped notification after the launch finishes`

### Task 2: Refresh an expired session instead of losing the tap

**Files:**
- Modify: `src/api/notifications.ts`, `src/context/pushRouting.ts`, `src/hooks/usePendingPushOpener.ts`, `src/hooks/useOpenNotifications.ts`
- Test: `src/context/__tests__/pushRouting.test.ts`, `src/hooks/__tests__/useOpenNotifications.test.tsx`

**Interfaces:**
- Produces: `resolveNotificationAction(token, request, fetchImpl?)`; `OpenNotificationOptions.fetchImpl?`, typed as `requestJson`'s `fetchImpl`.

- [ ] **Step 1: Write the failing tests:** `openNotification` passes `fetchImpl` to the request; with a `fetchImpl` that answers 200 after its own refresh, the chat opens; both callers pass `authFetch` from `useAuth()`.
- [ ] **Step 2: Run them and see them fail:** `npx jest pushRouting useOpenNotifications usePendingPushOpener --runInBand --silent`
- [ ] **Step 3: Implement.** `authFetch` already refreshes once on a 401 and retries.
- [ ] **Step 4: Run them and see them pass.**
- [ ] **Step 5: Commit** `fix(push): refresh an expired session when opening a notification`

### Task 3: Check on a device and document

**Files:** Modify `AGENTS.md`, `CLAUDE.md` (Notifications section), `TEST_RUNS.md`

- [ ] **Step 1:** `npm run typecheck`, `npm run lint -- --quiet`, `npm test -- --ci --silent`.
- [ ] **Step 2:** On a device or emulator that can receive pushes, for a chat message: app closed, app in background, app open on another screen. For a join request: app closed. Each must stay on its screen for 5 s. If no test device can receive a push, say so; do not report this as checked.
- [ ] **Step 3:** In the email and intro fields, type in the middle of a word on Android and iPhone; the cursor must stay after the typed letter.
- [ ] **Step 4:** Document that taps are queued until the launch finishes and must not navigate directly. Commit and open a PR.

## Release

The fixes reach phones only through a new iPhone and Android build (or an over-the-air update, not used on the production channel so far). Building and submitting needs the owner's go-ahead.
