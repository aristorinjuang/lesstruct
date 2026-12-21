import { ref, watch, computed } from 'vue'
import { defineStore } from 'pinia'
import type { NavigationItem } from '@/types/navigation'
import { useAuth } from '@/composables/useAuth'
import { useConfig } from '@/composables/useConfig'
import { useContentStore } from '@/stores/domain/content'
import { useRoleStore } from '@/stores/domain/role'

// Post types that have dedicated sidebar entries — exclude from dynamic nav
const DEDICATED_POST_TYPES = ['post', 'page', 'media', 'comment']

export const useNavigationStore = defineStore('navigation', () => {
  // State
  const activeItem = ref<string>('')
  const sidebarCollapsed = ref<boolean>(false)
  const isMobileMenuOpen = ref<boolean>(false)

  // Initialize from localStorage
  function initializeFromStorage() {
    if (typeof window === 'undefined') return

    // On tablet, always start collapsed regardless of localStorage
    const width = window.innerWidth
    if (width >= 768 && width <= 1023) {
      sidebarCollapsed.value = true
      return
    }

    const storedCollapsed = localStorage.getItem('sidebarCollapsed')
    if (storedCollapsed !== null) {
      sidebarCollapsed.value = storedCollapsed === 'true'
    }
  }

  // Watch sidebarCollapsed and persist to localStorage
  watch(
    sidebarCollapsed,
    (newValue) => {
      if (typeof window !== 'undefined') {
        try {
          localStorage.setItem('sidebarCollapsed', String(newValue))
        } catch {
          // Silently fail if localStorage is unavailable (quota exceeded, private browsing)
        }
      }
    },
    { immediate: false },
  )

  // Static navigation items (non-post-type). The Comments entry is hidden
  // when the comment system is disabled; the Orders and Payments entries
  // only exist on commerce installs (exported through the public config
  // extras).
  const staticNavigationItems = computed<NavigationItem[]>(() => {
    const { commentsEnabled, orders, payments, reactions } = useConfig()
    const items: NavigationItem[] = [
      { path: '/dashboard', label: 'Dashboard', icon: 'chart-bars', permission: 'admin' },
    ]
    if (orders.value) {
      items.push({ path: '/orders', label: 'Orders', icon: 'shopping-bag', permission: 'admin' })
      items.push({
        path: '/settings/invoice',
        label: 'Invoice settings',
        icon: 'document',
        permission: 'admin',
      })
    }
    if (payments.value) {
      items.push({
        path: '/payments',
        label: 'Payments',
        icon: 'document-text',
        permission: 'admin',
      })
    }
    if (commentsEnabled.value) {
      items.push({
        path: '/comment',
        label: 'Comments',
        icon: 'chat-bubble',
        permission: 'commentator',
      })
    }
    if (reactions?.value?.enabled && reactions.value.readLater !== false) {
      items.push({ path: '/read-later', label: 'Read later', icon: 'bookmark' })
    }
    return items
  })

  // Footer entries. Themes, Plugins, and Modules always stay: they manage the
  // installed artifacts regardless of AI configuration. The generator entries follow
  // the /api/health flags, so instances without an AI key never advertise a
  // surface that would only open to a "not configured" notice.
  const postFooterNavigationItems = computed<NavigationItem[]>(() => {
    const { themeGeneration, pluginGeneration, moduleGeneration, assistantEnabled } = useConfig()
    const items: NavigationItem[] = [
      { path: '/media', label: 'Media', icon: 'photo', permission: 'media' },
      { path: '/users', label: 'Users', icon: 'users', permission: 'admin' },
      { path: '/post-types', label: 'Post Types', icon: 'document-text', permission: 'admin' },
    ]
    if (assistantEnabled?.value === true) {
      items.push({ path: '/assistant', label: 'Assistant', icon: 'sparkles', permission: 'admin' })
    }
    if (themeGeneration.value) {
      items.push({
        path: '/theme-generator',
        label: 'Theme Generator',
        icon: 'sparkles',
        permission: 'admin',
      })
    }
    items.push({ path: '/themes', label: 'Themes', icon: 'swatch', permission: 'admin' })
    if (pluginGeneration.value) {
      items.push({
        path: '/plugin-generator',
        label: 'Plugin Generator',
        icon: 'sparkles',
        permission: 'admin',
      })
    }
    items.push({ path: '/plugins', label: 'Plugins', icon: 'puzzle-piece', permission: 'admin' })
    if (moduleGeneration.value) {
      items.push({
        path: '/module-generator',
        label: 'Module Generator',
        icon: 'sparkles',
        permission: 'admin',
      })
    }
    items.push({ path: '/modules', label: 'Modules', icon: 'puzzle-piece', permission: 'admin' })
    items.push({ path: '/import', label: 'Import', icon: 'arrow-down-tray', permission: 'admin' })
    items.push({ path: '/export', label: 'Export', icon: 'arrow-up-tray', permission: 'admin' })
    return items
  })

  // Dynamic post type navigation items (Posts, Pages, + custom types)
  const postTypeNavigationItems = computed<NavigationItem[]>(() => {
    const contentStore = useContentStore()
    const roleStore = useRoleStore()
    const allTypes = contentStore.postTypes ?? []

    // When config-driven capabilities are available, only surface the types the
    // caller can actually manage (the backend also scopes the post-type list for
    // non-admins). Without capabilities the legacy behavior is preserved.
    const manageable = new Set(roleStore.me?.postTypes ?? [])
    const scoped = roleStore.me ? allTypes.filter((pt) => manageable.has(pt.slug)) : allTypes

    const hiddenSlugs = new Set(scoped.filter((pt) => pt.hidden).map((pt) => pt.slug))

    const customTypes = scoped
      .filter((pt) => !DEDICATED_POST_TYPES.includes(pt.slug))
      .filter((pt) => !pt.hidden)
      .sort((a, b) => a.name.localeCompare(b.name))

    // Built-in types with dedicated entries. A hidden or unmanageable post type
    // (e.g. [[post_type]] slug = "post" hidden = true, or a role scoped to other
    // types) is absent from the visible list; its sidebar entry is skipped.
    // Without capabilities (legacy path), entries show by default before the
    // post-type list loads, so there is no flash on normal instances.
    const capabilityScoped = Boolean(roleStore.me)
    const items: NavigationItem[] = []
    if (
      (!capabilityScoped || scoped.some((pt) => pt.slug === 'post')) &&
      !hiddenSlugs.has('post')
    ) {
      items.push({
        path: '/content?type=post',
        label: 'Posts',
        icon: 'document-text',
        permission: 'content_creator',
      })
    }
    if (
      (!capabilityScoped || scoped.some((pt) => pt.slug === 'page')) &&
      !hiddenSlugs.has('page')
    ) {
      items.push({
        path: '/content?type=page',
        label: 'Pages',
        icon: 'document',
        permission: 'content_creator',
      })
    }

    for (const pt of customTypes) {
      items.push({
        path: `/content?type=${pt.slug}`,
        label: pt.name,
        icon: 'document-text',
        permission: 'content_creator',
      })
    }

    return items
  })

  // All navigation items (static + dynamic post types + footer)
  const allNavigationItems = computed<NavigationItem[]>(() => [
    ...staticNavigationItems.value,
    ...postTypeNavigationItems.value,
    ...postFooterNavigationItems.value,
  ])

  // Check if user has permission for a navigation item. When the config-driven
  // role capabilities are available (GET /api/v1/roles), items are gated by the
  // caller's capabilities; otherwise the legacy role-name mapping applies.
  function hasPermission(itemPermission: string | undefined): boolean {
    if (!itemPermission) {
      return true
    }

    const roleStore = useRoleStore()
    const me = roleStore.me

    // Config-driven capabilities: 'admin' → me.isAdmin, 'media' → me.media,
    // 'commentator' → me.comments, 'content_creator' → manages ≥1 post type.
    if (me) {
      if (itemPermission === 'admin') {
        return me.isAdmin
      }
      if (itemPermission === 'media') {
        return me.media
      }
      if (itemPermission === 'commentator') {
        return me.comments
      }
      if (itemPermission === 'content_creator') {
        return (me.postTypes ?? []).length > 0
      }
      return false
    }

    const { role } = useAuth()
    const userRole = role.value?.toLowerCase()

    if (!userRole) {
      return false
    }

    // Legacy mapping. Backend: 'Admin', 'Contributor', 'Commentator'.
    // Navigation: 'admin', 'content_creator', 'commentator', 'media'.
    if (itemPermission === 'admin') {
      return userRole === 'admin'
    }

    if (itemPermission === 'content_creator' || itemPermission === 'media') {
      return ['admin', 'contributor'].includes(userRole)
    }

    if (itemPermission === 'commentator') {
      return ['admin', 'contributor', 'commentator'].includes(userRole)
    }

    return false
  }

  // Filtered navigation items based on user's role
  const navigationItems = computed<NavigationItem[]>(() => {
    return allNavigationItems.value.filter((item) => hasPermission(item.permission))
  })

  // Actions
  function setActiveItem(path: string) {
    activeItem.value = path
  }

  function toggleSidebar() {
    sidebarCollapsed.value = !sidebarCollapsed.value
  }

  function setSidebarCollapsed(collapsed: boolean) {
    sidebarCollapsed.value = collapsed
  }

  function toggleMobileMenu() {
    isMobileMenuOpen.value = !isMobileMenuOpen.value
  }

  function closeMobileMenu() {
    isMobileMenuOpen.value = false
  }

  // Getters
  const activeNavigationItem = computed(() => {
    return navigationItems.value.find((item) => item.path === activeItem.value)
  })

  // Initialize on store creation
  initializeFromStorage()

  // Warm the config-driven role capabilities so navigation gates reflect the
  // caller's actual permissions once available (falls back to the legacy
  // name-based mapping while loading or on 404 roles_unavailable).
  void useRoleStore().load()

  return {
    // State
    activeItem,
    sidebarCollapsed,
    isMobileMenuOpen,
    navigationItems,

    // Actions
    setActiveItem,
    toggleSidebar,
    setSidebarCollapsed,
    toggleMobileMenu,
    closeMobileMenu,

    // Getters
    activeNavigationItem,
  }
})
