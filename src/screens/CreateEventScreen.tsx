import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import { Platform, StatusBar, useWindowDimensions, View } from 'react-native';

import {
  RouteProp,
  StackActions,
  useFocusEffect,
  useNavigation,
  useRoute,
} from '@react-navigation/native';
import { NativeStackNavigationProp } from '@react-navigation/native-stack';
import { Image } from 'expo-image';
import { KeyboardAwareScrollView } from 'react-native-keyboard-aware-scroll-view';
import { SafeAreaView, useSafeAreaInsets } from 'react-native-safe-area-context';

import CreateEventBottomSheet from '@components/CreateEventBottomSheet';
import { CoverKey, getRandomCoverKey } from '@constants/covers';
import { genderDisplayLabels, getAgeLabel, groupDisplayLabels } from '@constants/eventOptions';
import { useAuth } from '@context/AuthContext';
import { useCovers } from '@context/CoversContext';
import { UserEvent, useEvents } from '@context/EventsContext';
import { useCoverSheetTint } from '@hooks/useCoverSheetTint';
import { useEmailSignInFlow } from '@hooks/useEmailSignInFlow';
import { usePickEventCover } from '@hooks/usePickEventCover';
import type { PlaceDetail } from '@hooks/usePlacesAutocomplete';
import { useViewerLocation } from '@hooks/useViewerLocation';
import { completeEventCreation } from '@navigation/completeEventCreation';
import { navigationRef } from '@navigation/navigationRef';
import { RootStackParamList } from '@navigation/types';
import { trackEvent } from '@services/analytics';
import { triggerHaptic } from '@services/haptics';
import { logger } from '@services/logger';
import { spacing } from '@theme/index';
import { formatRangeAgeLabel } from '@utils/eventDisplay';
import { getAgeGroupsLabel } from '@utils/ageGroups';
import {
  formatPickerDateTimeValue,
  getMaxEventDateTime,
  isPastDateTimeSelection,
} from '@utils/dateTime';

import CreateEventDateTimeSheet from './create-event/CreateEventDateTimeSheet';
import {
  CreateEventFormState,
  buildCreateEventPayload,
  buildGuestEventDraft,
  createEmptyFormState,
  buildUpdateEventPayload,
  createFormStateFromEvent,
  getFormLocationDisplayName,
  normalizeCreateEventForm,
} from './create-event/createEventForm';
import CreateEventFormFields from './create-event/CreateEventFormFields';
import CreateEventHeader from './create-event/CreateEventHeader';
import CreateEventSheetContent, {
  getCreateEventSheetTitle,
} from './create-event/CreateEventSheetContent';
import CreateEventSubmitButton from './create-event/CreateEventSubmitButton';
import { useCreateEventForm } from './create-event/useCreateEventForm';
import { CreateEventSheet, useCreateEventSheets } from './create-event/useCreateEventSheets';
import styles from './CreateEventScreen.styles';

type CreateNavigation = NativeStackNavigationProp<RootStackParamList, 'CreateEvent'>;

type CreateRoute = RouteProp<RootStackParamList, 'CreateEvent'>;

const EVENT_DATE_WINDOW_DAYS = 30;

/** Shared validation for signed-in submission and the guest sign-in handoff. */
const getFormValidationError = (formState: CreateEventFormState): string | null => {
  if (!formState.eventName.trim() || !formState.description.trim() || !formState.location.trim()) {
    return 'All fields are required';
  }

  const now = new Date();
  const { normalizedDateTime } = normalizeCreateEventForm(formState);

  if (isPastDateTimeSelection(normalizedDateTime, now)) {
    return 'Please choose a future time';
  }

  return null;
};

const CreateEventScreen = () => {
  const navigation = useNavigation<CreateNavigation>();
  const route = useRoute<CreateRoute>();
  const { height: windowHeight } = useWindowDimensions();
  const { bottom: safeBottom } = useSafeAreaInsets();
  const {
    addUserEvent,
    updateUserEvent,
    events,
    queueGuestEvent,
    guestSubmissionError,
    isSubmittingGuest,
  } = useEvents();
  const { user } = useAuth();
  const { covers, resolveCover } = useCovers();
  const { countryCode } = useViewerLocation();
  const scrollViewRef = useRef<KeyboardAwareScrollView>(null);
  const createStartTrackedRef = useRef(false);
  const hasFocusedRef = useRef(false);
  const coversRef = useRef(covers);
  const [initialRandomCoverKey] = useState(() => getRandomCoverKey(covers));

  useEffect(() => {
    coversRef.current = covers;
  }, [covers]);

  // Responsive gap for spacing between form elements
  const responsiveGap = spacing.xs;
  const locationSheetHeight = useMemo(() => Math.round(windowHeight * 0.9), [windowHeight]);
  const descriptionSheetHeight = useMemo(() => Math.round(windowHeight * 0.5), [windowHeight]);

  const editEventIdParam = route.params?.editEventId;
  const editEventId =
    typeof editEventIdParam === 'string' && editEventIdParam.trim().length > 0
      ? editEventIdParam
      : undefined;
  const editEvent = editEventId ? events.find((eventItem) => eventItem.id === editEventId) : null;
  const isEditing = !!editEvent;
  const initialFormState = useMemo(
    () =>
      editEvent ? createFormStateFromEvent(editEvent) : createEmptyFormState(initialRandomCoverKey),
    [editEvent, initialRandomCoverKey],
  );
  const initialLocationDisplayName = useMemo(
    () => getFormLocationDisplayName(editEvent),
    [editEvent],
  );

  // White status bar over the dark cover backdrop, only while this screen is focused:
  // a hidden Create form is prepared in the background (usePrepareCreateEvent) and
  // must not restyle the screens in front of it. Popping the stack entry restores
  // whatever the screen underneath set (dark on Main, light on Event Details for Edit).
  useFocusEffect(
    useCallback(() => {
      const entry = StatusBar.pushStackEntry({ barStyle: 'light-content', animated: true });
      return () => StatusBar.popStackEntry(entry);
    }, []),
  );

  useFocusEffect(
    useCallback(() => {
      if (isEditing || createStartTrackedRef.current) return;
      createStartTrackedRef.current = true;
      trackEvent('event_create_started', {
        source: 'create_event_screen',
      }).catch(() => undefined);
    }, [isEditing]),
  );

  // Form state
  const {
    form,
    locationDisplayName,
    tempAgeRange,
    tempAgeGroupIds,
    setTempAgeGroupIds,
    tempGender,
    tempGroupType,
    setEventName,
    setDescription,
    setGroupType,
    setGender,
    setAgeRange,
    setSelectedDateTime,
    setCoverKey,
    setCoverAsset,
    selectLocation,
    setTempAgeRange,
    setTempGender,
    setTempGroupType,
    resetForm: resetFormFields,
    applyEventToForm: applyEventToFormFields,
    getCurrentFormState,
  } = useCreateEventForm(initialFormState, initialLocationDisplayName);

  // Sheet state
  const {
    activeSheet,
    renderedSheet,
    openSheet: presentSheet,
    closeActiveSheet,
    closeSheetImmediately,
  } = useCreateEventSheets();
  const [openedSheet, setOpenedSheet] = useState<CreateEventSheet | null>(null);
  // Email sign-in state lives here, not in the sheet content, so the sign-in sheet can
  // morph between its steps; it resets once that sheet has finished closing.
  const signInFlow = useEmailSignInFlow();
  const resetSignInFlow = signInFlow.reset;
  useEffect(() => {
    if (renderedSheet !== 'signIn') resetSignInFlow();
  }, [renderedSheet, resetSignInFlow]);
  const isSheetReady = activeSheet !== null && activeSheet === openedSheet;
  const openSheet = useCallback(
    (sheet: CreateEventSheet) => {
      setOpenedSheet(null);
      presentSheet(sheet);
    },
    [presentSheet],
  );

  // Submission state
  const submitInFlight = useRef(false);
  const [isSubmitting, setIsSubmitting] = useState(false);
  const [submitError, setSubmitError] = useState<string | null>(null);

  const pickerMinDate = useMemo(() => new Date(), [activeSheet]);

  const pickerMaxDate = useMemo(
    () => getMaxEventDateTime(new Date(), EVENT_DATE_WINDOW_DAYS),
    [activeSheet],
  );

  const resetForm = useCallback(() => {
    resetFormFields(getRandomCoverKey(coversRef.current));
    closeSheetImmediately();
    setSubmitError(null);
    setIsSubmitting(false);
  }, [closeSheetImmediately, resetFormFields]);

  const applyEventToForm = useCallback(
    (current: UserEvent) => {
      applyEventToFormFields(current);
      closeSheetImmediately();
      setSubmitError(null);
    },
    [applyEventToFormFields, closeSheetImmediately],
  );

  useFocusEffect(
    useCallback(() => {
      if (editEvent && editEventId) {
        applyEventToForm(editEvent);
      } else if (hasFocusedRef.current) {
        resetForm();
      } else {
        // The reducer was seeded with a random cover on first mount. Avoid a
        // second, transition-time reset while the full-screen Create route is
        // moving in from the bottom.
        hasFocusedRef.current = true;
        // A prepared form may have waited offscreen. Refresh the default time
        // on first actual focus, keeping the already prepared cover and views.
        const freshDateTime = createEmptyFormState(initialRandomCoverKey).selectedDateTime;
        if (freshDateTime.getTime() !== initialFormState.selectedDateTime.getTime()) {
          setSelectedDateTime(freshDateTime);
        }
      }
    }, [
      applyEventToForm,
      editEvent,
      editEventId,
      initialRandomCoverKey,
      initialFormState,
      resetForm,
      setSelectedDateTime,
    ]),
  );

  useEffect(() => {
    if (user && activeSheet === 'signIn') {
      closeActiveSheet();
    }
  }, [activeSheet, closeActiveSheet, user]);

  // Open sheet handlers - pickers set temp to current value first
  const onPickCover = useCallback(
    (asset: import('@api/eventCovers').CoverAsset) => {
      setCoverAsset(asset);
      closeActiveSheet();
    },
    [setCoverAsset, closeActiveSheet],
  );
  const coverPicker = usePickEventCover(onPickCover);
  const openCoverPicker = useCallback(() => {
    triggerHaptic('light');
    openSheet('cover');
  }, [openSheet]);

  const openAgePicker = useCallback(() => {
    triggerHaptic('light');
    setTempAgeRange(form.ageRange);
    setTempAgeGroupIds(form.ageGroupIds);
    openSheet('age');
  }, [form.ageRange, form.ageGroupIds, openSheet, setTempAgeRange, setTempAgeGroupIds]);

  const openGenderPicker = useCallback(() => {
    triggerHaptic('light');
    setTempGender(form.gender);
    openSheet('gender');
  }, [form.gender, openSheet, setTempGender]);

  const openGroupTypePicker = useCallback(() => {
    triggerHaptic('light');
    setTempGroupType(form.groupType);
    openSheet('groupType');
  }, [form.groupType, openSheet, setTempGroupType]);

  const openDateTimePicker = useCallback(() => {
    triggerHaptic('light');
    openSheet('dateTime');
  }, [openSheet]);

  const openLocationPicker = useCallback(() => {
    triggerHaptic('light');
    openSheet('location');
  }, [openSheet]);

  const openDescriptionEditor = useCallback(() => {
    triggerHaptic('light');
    openSheet('description');
  }, [openSheet]);

  // Commit the draft from the Description sheet, then close. (Dismiss without
  // Done keeps the draft local, so it is discarded.)
  const handleDescriptionDone = useCallback(
    (text: string) => {
      setDescription(text);
      closeActiveSheet();
    },
    [closeActiveSheet, setDescription],
  );

  // Confirm selection handlers
  const confirmAgeSelection = useCallback(
    (range: [number, number]) => {
      setAgeRange(range);
      closeActiveSheet();
    },
    [closeActiveSheet, setAgeRange],
  );

  const confirmGenderSelection = useCallback(() => {
    triggerHaptic('submit');
    setGender(tempGender);
    closeActiveSheet();
  }, [closeActiveSheet, setGender, tempGender]);

  const confirmGroupTypeSelection = useCallback(() => {
    triggerHaptic('submit');
    setGroupType(tempGroupType);
    closeActiveSheet();
  }, [closeActiveSheet, setGroupType, tempGroupType]);

  const selectedCoverUri = useMemo(
    () => form.coverAsset?.uri ?? form.coverUrl ?? resolveCover(form.coverKey),
    [form.coverKey, form.coverAsset, form.coverUrl, resolveCover],
  );
  // Create plan sheets take a hint of the cover's colour instead of plain white.
  const sheetSurfaceColor = useCoverSheetTint(selectedCoverUri);

  const contentContainerStyle = useMemo(
    () => [
      styles.content,
      {
        paddingBottom: 0,
        flexGrow: 1,
        gap: responsiveGap,
      },
    ],
    [responsiveGap],
  );

  const handleCoverSelect = useCallback(
    (key: CoverKey) => {
      triggerHaptic('selection');
      setCoverKey(key);
      closeActiveSheet();
    },
    [closeActiveSheet, setCoverKey],
  );

  const handleDateTimeConfirm = useCallback(
    (value: Date) => {
      setSelectedDateTime(value);
      closeActiveSheet();
    },
    [closeActiveSheet, setSelectedDateTime],
  );

  const handleLocationSelect = useCallback(
    (place: PlaceDetail) => {
      triggerHaptic('selection');
      const displayName = place.displayName || place.formattedAddress;
      const fullLocation =
        place.displayName && place.formattedAddress
          ? `${place.displayName}, ${place.formattedAddress}`
          : displayName;
      selectLocation({
        location: fullLocation,
        locationDisplayName: displayName,
        placeId: place.placeId,
        latitude: place.latitude,
        longitude: place.longitude,
      });
      closeActiveSheet();
    },
    [closeActiveSheet, selectLocation],
  );

  const handleSubmit = useCallback(
    async (formState: CreateEventFormState) => {
      if (submitInFlight.current || isSubmittingGuest) {
        return;
      }

      if (!user) {
        return;
      }

      submitInFlight.current = true;
      setSubmitError(null);
      setIsSubmitting(true);

      try {
        if (isEditing && editEventId) {
          await updateUserEvent(editEventId, buildUpdateEventPayload(formState));
          triggerHaptic('success');
          navigation.dispatch(
            StackActions.popTo(
              'EventDetails',
              {
                eventId: String(editEventId),
                origin: 'MyEvents',
                showEventUpdatedBadge: true,
              },
              { merge: true },
            ),
          );
        } else {
          const createdEventId = await addUserEvent(buildCreateEventPayload(formState, user));
          triggerHaptic('success');
          await completeEventCreation(
            navigation,
            navigationRef.isReady() ? navigationRef.getRootState() : undefined,
            createdEventId,
          );
        }
      } catch (err) {
        logger.error('Failed to submit event', err);
        triggerHaptic('error');
        setSubmitError(`Unable to ${isEditing ? 'update' : 'publish'} the event. Please try again`);
      } finally {
        submitInFlight.current = false;
        setIsSubmitting(false);
      }
    },
    [addUserEvent, editEventId, isEditing, isSubmittingGuest, navigation, updateUserEvent, user],
  );

  const handlePrimaryAction = () => {
    const formState = getCurrentFormState();

    const validationError = getFormValidationError(formState);
    if (validationError) {
      triggerHaptic('error');
      setSubmitError(validationError);
      return;
    }

    triggerHaptic('submit');

    if (!user) {
      queueGuestEvent(buildGuestEventDraft(formState));
      setSubmitError(null);
      openSheet('signIn');
      return;
    }

    void handleSubmit(formState);
  };

  const primaryButtonLabel = isEditing ? (isSubmitting ? 'Saving...' : 'Save') : 'Create';

  const ageLabel = useMemo(
    () =>
      form.ageSelectionMode === 'range'
        ? formatRangeAgeLabel(form.ageRange)
        : form.ageGroupIds
          ? getAgeGroupsLabel(form.ageGroupIds, form.ageRange)
          : getAgeLabel(form.ageRange),
    [form.ageRange, form.ageGroupIds, form.ageSelectionMode],
  );
  const dateTimeLabel = useMemo(
    () => formatPickerDateTimeValue(form.selectedDateTime),
    [form.selectedDateTime],
  );
  const selectedLocationLabel = locationDisplayName || form.location;

  return (
    <View style={styles.root}>
      <Image
        source={{ uri: selectedCoverUri }}
        style={styles.backgroundImage}
        contentFit="cover"
        cachePolicy="memory-disk"
        blurRadius={28}
        transition={150}
        testID="create-event-background-image"
      />
      <View style={styles.backgroundOverlay} />
      <SafeAreaView style={styles.safeArea} edges={['top']}>
        <CreateEventHeader isEditing={isEditing} onClose={() => navigation.goBack()} />
        <View style={[styles.overlay, styles.contentWrapper]}>
          <KeyboardAwareScrollView
            ref={scrollViewRef}
            style={styles.formScroll}
            contentContainerStyle={contentContainerStyle}
            showsVerticalScrollIndicator={false}
            keyboardShouldPersistTaps="handled"
            keyboardDismissMode={Platform.OS === 'ios' ? 'interactive' : 'on-drag'}
            enableOnAndroid={true}
            // Disable auto-scroll while a sheet is open: its focused TextInput
            // (Description / Location) lives in a separate Modal hierarchy, so
            // measuring it against this scroll view fails and logs
            // "Error measuring text field." The sheet handles its own keyboard.
            enableAutomaticScroll={activeSheet === null}
            extraScrollHeight={0}
            extraHeight={0}
            enableResetScrollToCoords={false}
            contentInsetAdjustmentBehavior="never"
          >
            <CreateEventFormFields
              selectedCoverUri={selectedCoverUri}
              eventName={form.eventName}
              description={form.description}
              groupTypeLabel={groupDisplayLabels[form.groupType]}
              genderLabel={genderDisplayLabels[form.gender]}
              ageLabel={ageLabel}
              dateTimeLabel={dateTimeLabel}
              selectedLocationLabel={selectedLocationLabel}
              onChangeEventName={setEventName}
              onOpenDescription={openDescriptionEditor}
              onOpenCoverPicker={openCoverPicker}
              onOpenGroupTypePicker={openGroupTypePicker}
              onOpenGenderPicker={openGenderPicker}
              onOpenAgePicker={openAgePicker}
              onOpenDateTimePicker={openDateTimePicker}
              onOpenLocationPicker={openLocationPicker}
            />

            <View style={styles.spacer} />

            <CreateEventSubmitButton
              label={primaryButtonLabel}
              submitError={submitError ?? guestSubmissionError}
              isSubmitting={isSubmitting || isSubmittingGuest}
              isEditing={isEditing}
              bottomInset={safeBottom}
              onPress={handlePrimaryAction}
            />
          </KeyboardAwareScrollView>
        </View>
      </SafeAreaView>

      {Platform.OS === 'android' ? (
        <CreateEventDateTimeSheet
          visible={activeSheet === 'dateTime'}
          value={form.selectedDateTime}
          minDate={pickerMinDate}
          maxDate={pickerMaxDate}
          onConfirm={handleDateTimeConfirm}
          onClose={closeActiveSheet}
          surfaceColor={sheetSurfaceColor}
        />
      ) : null}
      <CreateEventBottomSheet
        visible={activeSheet !== null && !(Platform.OS === 'android' && activeSheet === 'dateTime')}
        title={getCreateEventSheetTitle(renderedSheet)}
        surfaceColor={sheetSurfaceColor}
        onClose={closeActiveSheet}
        avoidKeyboard={renderedSheet === 'description' || renderedSheet === 'signIn'}
        contentKey={renderedSheet === 'signIn' ? signInFlow.view : undefined}
        onOpened={() => setOpenedSheet(renderedSheet)}
        snapHeight={
          renderedSheet === 'location'
            ? locationSheetHeight
            : renderedSheet === 'description'
              ? descriptionSheetHeight
              : undefined
        }
      >
        <CreateEventSheetContent
          renderedSheet={
            Platform.OS === 'android' && renderedSheet === 'dateTime' ? null : renderedSheet
          }
          activeSheet={activeSheet}
          isSheetReady={isSheetReady}
          selectedDateTime={form.selectedDateTime}
          pickerMinDate={pickerMinDate}
          pickerMaxDate={pickerMaxDate}
          onConfirmDateTime={handleDateTimeConfirm}
          onPickCover={coverPicker.pick}
          coverPickerError={coverPicker.error}
          isPickingCover={coverPicker.isPicking}
          coverKey={form.coverAsset || form.coverUploadId ? '' : form.coverKey}
          onSelectCover={handleCoverSelect}
          tempGroupType={tempGroupType}
          onSelectTempGroupType={setTempGroupType}
          onConfirmGroupType={confirmGroupTypeSelection}
          tempGender={tempGender}
          onSelectTempGender={setTempGender}
          onConfirmGender={confirmGenderSelection}
          tempAgeGroupIds={tempAgeGroupIds}
          tempAgeRange={tempAgeRange}
          onSelectTempAgeRange={setTempAgeRange}
          onConfirmAge={confirmAgeSelection}
          ageSelectionMode={form.ageSelectionMode}
          savedAgeRange={form.ageRange}
          hasCustomCover={!!(form.coverAsset || form.coverUrl || form.coverUploadId)}
          selectedLocationLabel={selectedLocationLabel}
          countryCode={countryCode}
          onSelectLocation={handleLocationSelect}
          description={form.description}
          onDescriptionDone={handleDescriptionDone}
          onClose={closeActiveSheet}
          signInFlow={signInFlow}
        />
      </CreateEventBottomSheet>
    </View>
  );
};

export default CreateEventScreen;
