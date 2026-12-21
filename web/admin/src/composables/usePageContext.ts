import { computed } from 'vue'
import { useRoute } from 'vue-router'
import { assistantStrings } from '@/utils/assistantStrings'
import { useThemegenStore } from '@/stores/domain/themegen'

/**
 * A short label for the page the owner is on, sent with each message
 * so the assistant knows where the request came from: the route title
 * plus a human name when the route carries one. A raw numeric id is
 * not sent: "From Content › 12" tells neither side anything useful.
 */
export function pageContextLabel(
  title: string | null | undefined,
  params: Record<string, unknown>,
  itemName?: string | null,
): string {
  if (!title) return ''
  // No route carries a `name` param; the selected item (e.g. the theme
  // being previewed) is passed in by the caller instead.
  const fromParams = params.name
  const suffix =
    itemName ||
    (typeof fromParams === 'string' && fromParams ? fromParams : '')
  return assistantStrings.fromPage(title, suffix || undefined)
}

/** Suggestions that follow the page the owner is on. */
export function suggestionsForTitle(title: string | null | undefined): string[] {
  if (title === 'Themes') return [...assistantStrings.suggestionsThemes]
  if (title === 'Content') return [...assistantStrings.suggestionsContent]
  return [...assistantStrings.suggestionsDefault]
}

export function usePageContext() {
  const route = useRoute()
  const themegen = useThemegenStore()
  const label = computed(() => {
    const title = typeof route.meta.title === 'string' ? route.meta.title : null
    return pageContextLabel(
      title,
      route.params as Record<string, unknown>,
      title === 'Themes' ? themegen.previewTheme : null,
    )
  })
  const suggestions = computed(() =>
    suggestionsForTitle(typeof route.meta.title === 'string' ? route.meta.title : null),
  )
  return { label, suggestions }
}
