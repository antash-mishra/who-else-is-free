import EventActionBadge from '@components/EventActionBadge';
import EventActionOverlay from '@components/EventActionOverlay';
import SignInSheet from '@components/auth/SignInSheet';

type ActionMenuItem = {
  label: string;
  onPress: () => void;
  destructive?: boolean;
  loading?: boolean;
  disabled?: boolean;
};

type EventDetailsOverlayRoutesProps = {
  shouldShowInvitePrompt: boolean;
  inviteMessage: string;
  onInviteMessageChange: (text: string) => void;
  onSendInvite: () => void;
  inviteError: string | null;
  isSendingInvite: boolean;
  onCloseInvitePrompt: () => void;
  showDeleteConfirm: boolean;
  onDelete: () => void;
  onDeleteCancel: () => void;
  /** Delete, leave and report confirmations navigate away only after their sheet has closed. */
  onExitSheetClosed: () => void;
  deleteError: string | null;
  isDeleting: boolean;
  showReportPrompt: boolean;
  onCloseReportPrompt: () => void;
  reportTargetName?: string | null;
  reportMessage: string;
  onReportMessageChange: (text: string) => void;
  onSubmitReport: () => void;
  reportError: string | null;
  isSubmittingReport: boolean;
  showMenuOverlay: boolean;
  onCloseMenuOverlay: () => void;
  menuItems: ActionMenuItem[];
  showViewIntroOverlay: boolean;
  onCloseViewIntroOverlay: () => void;
  userIntroMessage: string | null;
  showLeaveConfirm: boolean;
  onLeaveEvent: () => void;
  onLeaveCancel: () => void;
  isLeaving: boolean;
  leaveError: string | null;
  showMemberMenu: boolean;
  onCloseMemberMenu: () => void;
  selectedMemberName?: string | null;
  onReportMemberFromMenu: () => void;
  onRemovePromptFromMenu: () => void;
  showReportMemberConfirm: boolean;
  onReportMemberConfirm: () => void;
  onReportMemberCancel: () => void;
  showRemoveConfirm: boolean;
  onRemoveMember: () => void;
  onRemoveCancel: () => void;
  isRemovingMember: boolean;
  removeError: string | null;
  isSingleEvent: boolean;
  showEventUpdatedBadge: boolean;
  onEventUpdatedBadgeHidden: () => void;
  showRequestSentBadge: boolean;
  onRequestSentBadgeHidden: () => void;
  showRequestCancelledBadge: boolean;
  onRequestCancelledBadgeHidden: () => void;
  removedMemberBadgeLabel: string | null;
  onRemovedMemberBadgeHidden: () => void;
  reportedMemberBadgeLabel: string | null;
  onReportedMemberBadgeHidden: () => void;
  /** User-facing share failure from `useSharePlan`, shown as a toast. */
  shareErrorLabel?: string | null;
  onShareErrorHidden?: () => void;
  signInVisible: boolean;
  onCloseSignIn: () => void;
  onSignInSuccess: (profileComplete: boolean) => void;
};

const getFirstName = (name?: string | null, fallback = 'Member') =>
  name?.trim().split(/\s+/)[0] || fallback;

const EventDetailsOverlayRoutes = ({
  shouldShowInvitePrompt,
  inviteMessage,
  onInviteMessageChange,
  onSendInvite,
  inviteError,
  isSendingInvite,
  onCloseInvitePrompt,
  showDeleteConfirm,
  onDelete,
  onDeleteCancel,
  onExitSheetClosed,
  deleteError,
  isDeleting,
  showReportPrompt,
  onCloseReportPrompt,
  reportTargetName,
  reportMessage,
  onReportMessageChange,
  onSubmitReport,
  reportError,
  isSubmittingReport,
  showMenuOverlay,
  onCloseMenuOverlay,
  menuItems,
  showViewIntroOverlay,
  onCloseViewIntroOverlay,
  userIntroMessage,
  showLeaveConfirm,
  onLeaveEvent,
  onLeaveCancel,
  isLeaving,
  leaveError,
  showMemberMenu,
  onCloseMemberMenu,
  selectedMemberName,
  onReportMemberFromMenu,
  onRemovePromptFromMenu,
  showReportMemberConfirm,
  onReportMemberConfirm,
  onReportMemberCancel,
  showRemoveConfirm,
  onRemoveMember,
  onRemoveCancel,
  isRemovingMember,
  removeError,
  isSingleEvent,
  showEventUpdatedBadge,
  onEventUpdatedBadgeHidden,
  showRequestSentBadge,
  onRequestSentBadgeHidden,
  showRequestCancelledBadge,
  onRequestCancelledBadgeHidden,
  removedMemberBadgeLabel,
  onRemovedMemberBadgeHidden,
  reportedMemberBadgeLabel,
  onReportedMemberBadgeHidden,
  shareErrorLabel,
  onShareErrorHidden,
  signInVisible,
  onCloseSignIn,
  onSignInSuccess,
}: EventDetailsOverlayRoutesProps) => {
  const memberFirstName = getFirstName(selectedMemberName);
  const memberTitleName = getFirstName(selectedMemberName, 'this member');

  return (
    <>
      <EventActionOverlay
        isVisible={shouldShowInvitePrompt}
        onBackdropPress={isSendingInvite ? undefined : onCloseInvitePrompt}
        type="invite"
        inviteMessage={inviteMessage}
        onInviteMessageChange={onInviteMessageChange}
        onSendInvite={onSendInvite}
        inviteError={inviteError}
        inviteSubmitting={isSendingInvite}
        inviteDisabled={!inviteMessage.trim()}
      />
      <EventActionOverlay
        isVisible={showDeleteConfirm}
        onBackdropPress={isDeleting ? undefined : onDeleteCancel}
        onClosed={onExitSheetClosed}
        type="confirm"
        title="Delete this plan?"
        description="This will remove the plan for everyone and can't be undone."
        confirmLabel="Delete plan"
        cancelLabel="Cancel"
        confirmTone="destructive"
        onConfirm={onDelete}
        onCancel={onDeleteCancel}
        isConfirmLoading={isDeleting}
        confirmLoadingLabel="Deleting plan..."
        errorMessage={deleteError}
      />
      <EventActionOverlay
        isVisible={showReportPrompt}
        onBackdropPress={isSubmittingReport ? undefined : onCloseReportPrompt}
        onClosed={onExitSheetClosed}
        type="report"
        placeholder={
          reportTargetName != null
            ? `Tell us why you're reporting ${getFirstName(reportTargetName, 'this member')}`
            : undefined
        }
        reportMessage={reportMessage}
        onReportMessageChange={onReportMessageChange}
        onSubmitReport={onSubmitReport}
        reportError={reportError}
        reportSubmitting={isSubmittingReport}
        reportDisabled={!reportMessage.trim()}
      />
      <EventActionOverlay
        isVisible={showMenuOverlay}
        onBackdropPress={onCloseMenuOverlay}
        onClosed={onExitSheetClosed}
        type="menu"
        items={menuItems}
      />
      <EventActionOverlay
        isVisible={showViewIntroOverlay}
        onBackdropPress={onCloseViewIntroOverlay}
        type="viewIntro"
        introMessage={userIntroMessage ?? ''}
        onDismiss={onCloseViewIntroOverlay}
      />
      <EventActionOverlay
        isVisible={showLeaveConfirm}
        onBackdropPress={isLeaving ? undefined : onLeaveCancel}
        onClosed={onExitSheetClosed}
        type="confirm"
        title="Leave this plan?"
        description="You'll need to request to join again if you change your mind."
        confirmLabel="Leave plan"
        cancelLabel="Cancel"
        confirmTone="destructive"
        onConfirm={onLeaveEvent}
        onCancel={onLeaveCancel}
        isConfirmLoading={isLeaving}
        confirmLoadingLabel="Leaving plan..."
        errorMessage={leaveError}
      />
      <EventActionOverlay
        isVisible={showMemberMenu}
        onBackdropPress={onCloseMemberMenu}
        type="menu"
        items={[
          {
            label: `Report & block ${memberFirstName}`,
            onPress: onReportMemberFromMenu,
          },
          {
            label: `Remove ${memberFirstName}`,
            onPress: onRemovePromptFromMenu,
            destructive: true,
          },
        ]}
      />
      <EventActionOverlay
        isVisible={showReportMemberConfirm}
        onBackdropPress={onReportMemberCancel}
        type="confirm"
        title={`Report & block ${memberTitleName}?`}
        description="They won't be able to interact with you on future plans. Their report will be reviewed by our team."
        confirmLabel="Report & block"
        cancelLabel="Cancel"
        confirmTone="destructive"
        onConfirm={onReportMemberConfirm}
        onCancel={onReportMemberCancel}
      />
      <EventActionOverlay
        isVisible={showRemoveConfirm}
        onBackdropPress={isRemovingMember ? undefined : onRemoveCancel}
        type="confirm"
        title={`Remove ${memberTitleName}?`}
        description={
          isSingleEvent
            ? 'They will be removed from this plan and your 1:1 chat will be deleted.'
            : 'They will be removed from this plan and group chat.'
        }
        confirmLabel="Remove"
        cancelLabel="Cancel"
        confirmTone="destructive"
        onConfirm={onRemoveMember}
        onCancel={onRemoveCancel}
        isConfirmLoading={isRemovingMember}
        confirmLoadingLabel="Removing..."
        errorMessage={removeError}
      />
      <EventActionBadge
        visible={showEventUpdatedBadge}
        label="Plan details updated"
        onHidden={onEventUpdatedBadgeHidden}
      />
      <EventActionBadge
        visible={showRequestSentBadge}
        label="Request sent"
        onHidden={onRequestSentBadgeHidden}
      />
      <EventActionBadge
        visible={showRequestCancelledBadge}
        label="Request cancelled"
        onHidden={onRequestCancelledBadgeHidden}
      />
      <EventActionBadge
        visible={removedMemberBadgeLabel != null}
        label={removedMemberBadgeLabel ?? ''}
        onHidden={onRemovedMemberBadgeHidden}
      />
      <EventActionBadge
        visible={reportedMemberBadgeLabel != null}
        label={reportedMemberBadgeLabel ?? ''}
        onHidden={onReportedMemberBadgeHidden}
      />
      <EventActionBadge
        visible={shareErrorLabel != null}
        label={shareErrorLabel ?? ''}
        onHidden={onShareErrorHidden}
      />
      <SignInSheet
        visible={signInVisible}
        onClose={onCloseSignIn}
        onSignInSuccess={onSignInSuccess}
      />
    </>
  );
};

export default EventDetailsOverlayRoutes;
