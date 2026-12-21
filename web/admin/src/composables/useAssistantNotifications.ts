import { ref, watch } from 'vue'
import { useAssistantStore } from '@/stores/domain/assistant'
import { assistantStrings } from '@/utils/assistantStrings'
import { proposalTheme } from '@/utils/assistant'
import type { Proposal } from '@/types/assistant'

const ENABLED_KEY = 'lesstruct_assistant_notifications'
const ASKED_KEY = 'lesstruct_assistant_notification_asked'
// A follow-up or undo record first seen applied only announces when
// it was applied within this window; older records are thread
// history replayed on load, not news.
const RECENT_APPLIED_MS = 5 * 60 * 1000

/**
 * Browser notifications for assistant work that finishes while the
 * tab is hidden. Permission is asked once, the first time the owner
 * closes the panel while work runs; the on/off switch is remembered
 * per browser. Completions are detected by watching the store's
 * message and proposal states: a state already terminal when this
 * composable starts is seeded, never announced.
 */
export function useAssistantNotifications() {
  const store = useAssistantStore()

  const enabled = ref<boolean>(loadEnabled())

  function loadEnabled(): boolean {
    try {
      return localStorage.getItem(ENABLED_KEY) !== 'off'
    } catch {
      return true
    }
  }

  function setEnabled(next: boolean) {
    enabled.value = next
    try {
      if (next) {
        localStorage.removeItem(ENABLED_KEY)
      } else {
        localStorage.setItem(ENABLED_KEY, 'off')
      }
    } catch {
      // Storage unavailable: the switch holds for this visit only.
    }
  }

  /** Ask for notification permission at most once per browser. */
  async function askPermissionOnce(): Promise<void> {
    if (typeof Notification === 'undefined') return
    try {
      if (localStorage.getItem(ASKED_KEY) !== null) return
      // Record the ask before requesting, so a denied or dismissed
      // prompt is never shown twice either.
      localStorage.setItem(ASKED_KEY, '1')
    } catch {
      return
    }
    if (Notification.permission !== 'default') return
    try {
      await Notification.requestPermission()
    } catch {
      // A refused prompt leaves permission untouched.
    }
  }

  /** Send one notification when the tab is hidden and notices are on. */
  function notifyFinished(message: string): boolean {
    if (!enabled.value) return false
    if (typeof document !== 'undefined' && !document.hidden) return false
    if (typeof Notification === 'undefined' || Notification.permission !== 'granted') {
      return false
    }
    try {
      new Notification(assistantStrings.assistantName, { body: message })
    } catch {
      return false
    }
    return true
  }

  function proposalReadyMessage(proposal: Proposal): string {
    // Follow-up and undo titles are finished sentences already
    // ("Theme candle-shop is live"), so they are the body as-is.
    if (proposal.kind === 'followup' || proposal.kind === 'undo') {
      return proposal.title
    }
    const theme = proposalTheme(proposal)
    if (theme && proposal.kind.startsWith('theme.')) {
      return assistantStrings.notificationThemeReady(theme)
    }
    return assistantStrings.notificationProposalReady(proposal.title)
  }

  function appliedRecently(appliedAt: string): boolean {
    const applied = Date.parse(appliedAt)
    if (Number.isNaN(applied)) return false
    const age = Date.now() - applied
    return age >= 0 && age <= RECENT_APPLIED_MS
  }

  // Previous state per message/proposal, seeded from the store as
  // it stands now so only transitions after this point announce.
  const previous = new Map<string, string>()
  for (const thread of Object.values(store.threads)) {
    for (const message of thread.messages) {
      previous.set(`m:${message.id}`, message.state)
    }
    for (const proposal of thread.proposals) {
      previous.set(`p:${proposal.id}`, proposal.state)
    }
  }

  watch(
    () =>
      Object.values(store.threads)
        .map((thread) => [
          ...thread.messages.map((m) => `m:${m.id}:${m.state}`),
          ...thread.proposals.map((p) => `p:${p.id}:${p.state}`),
        ])
        .flat()
        .join('|'),
    () => {
      for (const thread of Object.values(store.threads)) {
        for (const message of thread.messages) {
          const key = `m:${message.id}`
          const before = previous.get(key)
          if (
            before !== undefined &&
            (before === 'pending' || before === 'running') &&
            message.role === 'assistant'
          ) {
            if (message.state === 'complete') {
              notifyFinished(assistantStrings.notificationReplyReady)
            } else if (message.state === 'failed') {
              notifyFinished(assistantStrings.notificationReplyFailed)
            }
          }
          previous.set(key, message.state)
        }
        for (const proposal of thread.proposals) {
          const key = `p:${proposal.id}`
          const before = previous.get(key)
          // Follow-up and undo records are created already applied
          // and the server never publishes `applying` for them, so
          // their first sighting as applied is the finish itself.
          const appliedOutcome =
            proposal.state === 'applied' &&
            (proposal.kind === 'followup' || proposal.kind === 'undo') &&
            appliedRecently(proposal.appliedAt)
          const finishedApply =
            before !== undefined && (before === 'proposed' || before === 'applying')
          if (finishedApply && proposal.state === 'applied') {
            notifyFinished(proposalReadyMessage(proposal))
          } else if (finishedApply && proposal.state === 'failed') {
            notifyFinished(assistantStrings.notificationProposalFailed(proposal.title))
          } else if (before === undefined && appliedOutcome) {
            notifyFinished(proposalReadyMessage(proposal))
          }
          previous.set(key, proposal.state)
        }
      }
    },
  )

  return { enabled, setEnabled, askPermissionOnce, notifyFinished }
}
