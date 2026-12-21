import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { ref } from 'vue'

// Mock useAuth composable BEFORE importing the store
const roleRef = ref('Admin')
vi.mock('@/composables/useAuth', () => ({
  useAuth: vi.fn(() => ({
    role: roleRef,
  })),
}))

// Mock useConfig so tests can control the comments flag, the commerce config
// extras, and the /api/health generator flags without network calls.
const ordersRef = ref<{ currency: string } | null>(null)
const reactionsRef = ref<{ enabled: boolean; clap: boolean; readLater: boolean; maxClaps: number; showCounts: boolean } | null>(null)
const paymentsRef = ref<{ methods: string[]; gateway: boolean } | null>(null)
const themeGenerationRef = ref(true)
const pluginGenerationRef = ref(true)
const moduleGenerationRef = ref(true)
const assistantEnabledRef = ref(false)
vi.mock('@/composables/useConfig', () => ({
  useConfig: vi.fn(() => ({
    commentsEnabled: ref(true),
    reactions: reactionsRef,
    orders: ordersRef,
    payments: paymentsRef,
    themeGeneration: themeGenerationRef,
    pluginGeneration: pluginGenerationRef,
    moduleGeneration: moduleGenerationRef,
    assistantEnabled: assistantEnabledRef,
  })),
}))

// Mock the content store so tests can inject postTypes (incl. hidden ones).
// The getter unwraps the ref like a real Pinia store proxy would.
const postTypesRef = ref<PostType[]>([])
vi.mock('@/stores/domain/content', () => ({
  useContentStore: vi.fn(() => ({
    get postTypes() {
      return postTypesRef.value
    },
  })),
}))

// Mock the role store so tests can control the config-driven capabilities
// (or leave them null for the legacy name-based mapping) without a network call.
const roleStoreState = {
  roles: [] as { name: string }[],
  me: null as {
    role: string
    postTypes: string[]
    publish: boolean
    media: boolean
    comments: boolean
    isAdmin: boolean
  } | null,
  capabilitiesLoaded: false,
  isLoading: false,
  error: null,
  load: vi.fn(),
}
vi.mock('@/stores/domain/role', () => ({
  useRoleStore: vi.fn(() => roleStoreState),
}))

import { useNavigationStore } from './navigation'
import type { PostType } from '@/types/posttype'

describe('NavigationStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    postTypesRef.value = []
    roleStoreState.me = null
    roleStoreState.roles = []
    roleStoreState.capabilitiesLoaded = false
    roleRef.value = 'Admin'
    ordersRef.value = null
    reactionsRef.value = {
      enabled: true,
      clap: true,
      readLater: true,
      maxClaps: 20,
      showCounts: true,
    }
    paymentsRef.value = null
    themeGenerationRef.value = true
    pluginGenerationRef.value = true
    moduleGenerationRef.value = true
    assistantEnabledRef.value = false
    // Clear localStorage
    localStorage.clear()
  })

  afterEach(() => {
    // Reset window.innerWidth to desktop default after tests that modify it
    Object.defineProperty(window, 'innerWidth', {
      writable: true,
      configurable: true,
      value: 1024,
    })
  })

  describe('initial state', () => {
    it('should have correct initial state', () => {
      const store = useNavigationStore()

      expect(store.activeItem).toBe('')
      expect(store.sidebarCollapsed).toBe(false)
      expect(store.isMobileMenuOpen).toBe(false)
    })

    it('should load sidebar collapsed state from localStorage', () => {
      localStorage.setItem('sidebarCollapsed', 'true')
      const store = useNavigationStore()

      expect(store.sidebarCollapsed).toBe(true)
    })

    it('should load sidebar expanded state from localStorage', () => {
      localStorage.setItem('sidebarCollapsed', 'false')
      const store = useNavigationStore()

      expect(store.sidebarCollapsed).toBe(false)
    })

    it('should start collapsed on tablet regardless of localStorage', () => {
      // Simulate tablet viewport (768px - 1023px)
      Object.defineProperty(window, 'innerWidth', {
        writable: true,
        configurable: true,
        value: 800,
      })

      // Set localStorage to expanded
      localStorage.setItem('sidebarCollapsed', 'false')

      const store = useNavigationStore()

      // Should be collapsed on tablet despite localStorage saying expanded
      expect(store.sidebarCollapsed).toBe(true)
    })

    it('should use localStorage on desktop', () => {
      // Simulate desktop viewport (1024px+)
      Object.defineProperty(window, 'innerWidth', {
        writable: true,
        configurable: true,
        value: 1200,
      })

      localStorage.setItem('sidebarCollapsed', 'true')

      const store = useNavigationStore()

      // Should respect localStorage on desktop
      expect(store.sidebarCollapsed).toBe(true)
    })
  })

  describe('navigation items', () => {
    it('should have all required navigation items', () => {
      const store = useNavigationStore()

      expect(store.navigationItems).toHaveLength(16)
      expect(store.navigationItems).toEqual([
        { path: '/dashboard', label: 'Dashboard', icon: 'chart-bars', permission: 'admin' },
        { path: '/comment', label: 'Comments', icon: 'chat-bubble', permission: 'commentator' },
        { path: '/read-later', label: 'Read later', icon: 'bookmark' },
        {
          path: '/content?type=post',
          label: 'Posts',
          icon: 'document-text',
          permission: 'content_creator',
        },
        {
          path: '/content?type=page',
          label: 'Pages',
          icon: 'document',
          permission: 'content_creator',
        },
        { path: '/media', label: 'Media', icon: 'photo', permission: 'media' },
        { path: '/users', label: 'Users', icon: 'users', permission: 'admin' },
        { path: '/post-types', label: 'Post Types', icon: 'document-text', permission: 'admin' },
        {
          path: '/theme-generator',
          label: 'Theme Generator',
          icon: 'sparkles',
          permission: 'admin',
        },
        { path: '/themes', label: 'Themes', icon: 'swatch', permission: 'admin' },
        {
          path: '/plugin-generator',
          label: 'Plugin Generator',
          icon: 'sparkles',
          permission: 'admin',
        },
        { path: '/plugins', label: 'Plugins', icon: 'puzzle-piece', permission: 'admin' },
        {
          path: '/module-generator',
          label: 'Module Generator',
          icon: 'sparkles',
          permission: 'admin',
        },
        { path: '/modules', label: 'Modules', icon: 'puzzle-piece', permission: 'admin' },
        { path: '/import', label: 'Import', icon: 'arrow-down-tray', permission: 'admin' },
        { path: '/export', label: 'Export', icon: 'arrow-up-tray', permission: 'admin' },
      ])
    })

    it('should omit a hidden built-in post type from the sidebar', () => {
      // The backend admin post-type list includes hidden types with their
      // hidden flag; the sidebar must skip the dedicated entry for them.
      postTypesRef.value = [
        { name: 'Post', slug: 'post', supports: ['title', 'content'], hidden: true },
        { name: 'Page', slug: 'page', supports: ['title', 'content'] },
      ]
      const store = useNavigationStore()

      expect(store.navigationItems).toEqual([
        { path: '/dashboard', label: 'Dashboard', icon: 'chart-bars', permission: 'admin' },
        { path: '/comment', label: 'Comments', icon: 'chat-bubble', permission: 'commentator' },
        { path: '/read-later', label: 'Read later', icon: 'bookmark' },
        {
          path: '/content?type=page',
          label: 'Pages',
          icon: 'document',
          permission: 'content_creator',
        },
        { path: '/media', label: 'Media', icon: 'photo', permission: 'media' },
        { path: '/users', label: 'Users', icon: 'users', permission: 'admin' },
        { path: '/post-types', label: 'Post Types', icon: 'document-text', permission: 'admin' },
        {
          path: '/theme-generator',
          label: 'Theme Generator',
          icon: 'sparkles',
          permission: 'admin',
        },
        { path: '/themes', label: 'Themes', icon: 'swatch', permission: 'admin' },
        {
          path: '/plugin-generator',
          label: 'Plugin Generator',
          icon: 'sparkles',
          permission: 'admin',
        },
        { path: '/plugins', label: 'Plugins', icon: 'puzzle-piece', permission: 'admin' },
        {
          path: '/module-generator',
          label: 'Module Generator',
          icon: 'sparkles',
          permission: 'admin',
        },
        { path: '/modules', label: 'Modules', icon: 'puzzle-piece', permission: 'admin' },
        { path: '/import', label: 'Import', icon: 'arrow-down-tray', permission: 'admin' },
        { path: '/export', label: 'Export', icon: 'arrow-up-tray', permission: 'admin' },
      ])
    })

    it('should omit hidden custom post types from the sidebar', () => {
      postTypesRef.value = [
        { name: 'Post', slug: 'post', supports: ['title', 'content'] },
        { name: 'Page', slug: 'page', supports: ['title', 'content'] },
        { name: 'Secret', slug: 'secret', supports: ['title', 'content'], hidden: true },
        { name: 'Visible', slug: 'visible', supports: ['title', 'content'] },
      ]
      const store = useNavigationStore()

      const paths = store.navigationItems.map((item) => item.path)
      expect(paths).toContain('/content?type=visible')
      expect(paths).not.toContain('/content?type=secret')
      expect(paths).toContain('/content?type=post')
      expect(paths).toContain('/content?type=page')
    })

    it('should gate navigation by config-driven capabilities', () => {
      roleStoreState.me = {
        role: 'Editor',
        postTypes: ['article'],
        publish: true,
        media: false,
        comments: false,
        isAdmin: false,
      }
      roleStoreState.capabilitiesLoaded = true
      postTypesRef.value = [
        { name: 'Post', slug: 'post', supports: ['title', 'content'] },
        { name: 'Page', slug: 'page', supports: ['title', 'content'] },
        { name: 'Article', slug: 'article', supports: ['title', 'content'] },
      ]
      const store = useNavigationStore()

      const paths = store.navigationItems.map((item) => item.path)
      expect(paths).toContain('/content?type=article')
      expect(paths).not.toContain('/content?type=post')
      expect(paths).not.toContain('/content?type=page')
      expect(paths).not.toContain('/dashboard')
      expect(paths).not.toContain('/users')
      expect(paths).not.toContain('/import')
      expect(paths).not.toContain('/export')
      expect(paths).not.toContain('/media')
      expect(paths).not.toContain('/comment')
    })

    it('should show media for a role with the media capability but no post types', () => {
      roleStoreState.me = {
        role: 'Photographer',
        postTypes: [],
        publish: false,
        media: true,
        comments: false,
        isAdmin: false,
      }
      roleStoreState.capabilitiesLoaded = true
      postTypesRef.value = [{ name: 'Post', slug: 'post', supports: ['title', 'content'] }]
      const store = useNavigationStore()

      const paths = store.navigationItems.map((item) => item.path)
      expect(paths).toContain('/media')
      expect(paths).not.toContain('/content?type=post')
      expect(paths).not.toContain('/dashboard')
    })

    it('should show the orders entry only on commerce installs', () => {
      const store = useNavigationStore()
      expect(store.navigationItems.map((item) => item.path)).not.toContain('/orders')
      expect(store.navigationItems.map((item) => item.path)).not.toContain('/settings/invoice')

      ordersRef.value = { currency: 'IDR' }
      const paths = store.navigationItems.map((item) => item.path)
      expect(paths).toContain('/orders')
      expect(store.navigationItems).toContainEqual({
        path: '/orders',
        label: 'Orders',
        icon: 'shopping-bag',
        permission: 'admin',
      })
      expect(paths).toContain('/settings/invoice')
      expect(store.navigationItems).toContainEqual({
        path: '/settings/invoice',
        label: 'Invoice settings',
        icon: 'document',
        permission: 'admin',
      })
    })

    it('should show the payments entry only on commerce installs', () => {
      const store = useNavigationStore()
      expect(store.navigationItems.map((item) => item.path)).not.toContain('/payments')

      paymentsRef.value = { methods: ['manual'], gateway: false }
      const paths = store.navigationItems.map((item) => item.path)
      expect(paths).toContain('/payments')
      expect(store.navigationItems).toContainEqual({
        path: '/payments',
        label: 'Payments',
        icon: 'document-text',
        permission: 'admin',
      })
    })

    it('should hide the theme generator entry when theme generation is disabled', () => {
      themeGenerationRef.value = false
      const store = useNavigationStore()

      const paths = store.navigationItems.map((item) => item.path)
      expect(paths).not.toContain('/theme-generator')
      expect(paths).toContain('/themes')
    })

    it('should show the assistant entry only when the assistant is enabled', () => {
      const store = useNavigationStore()
      expect(store.navigationItems.map((item) => item.path)).not.toContain('/assistant')

      assistantEnabledRef.value = true
      expect(store.navigationItems).toContainEqual({
        path: '/assistant',
        label: 'Assistant',
        icon: 'sparkles',
        permission: 'admin',
      })
    })

    it('should hide the plugin generator entry when plugin generation is disabled', () => {
      pluginGenerationRef.value = false
      const store = useNavigationStore()

      const paths = store.navigationItems.map((item) => item.path)
      expect(paths).not.toContain('/plugin-generator')
      expect(paths).toContain('/plugins')
    })

    it.each(['Admin', 'Contributor', 'Commentator'])(
      'should show the read later entry for %s when reactions are enabled',
      (role) => {
        roleRef.value = role
        const store = useNavigationStore()

        expect(store.navigationItems.map((item) => item.path)).toContain('/read-later')
      },
    )

    it('should hide the read later entry when the reactions config is absent', () => {
      reactionsRef.value = null
      const store = useNavigationStore()

      expect(store.navigationItems.map((item) => item.path)).not.toContain('/read-later')
    })

    it('should hide the read later entry when reactions are disabled', () => {
      reactionsRef.value = {
        enabled: false,
        clap: false,
        readLater: false,
        maxClaps: 20,
        showCounts: false,
      }
      const store = useNavigationStore()

      expect(store.navigationItems.map((item) => item.path)).not.toContain('/read-later')
    })

    it('should hide the read later entry when read later is off', () => {
      reactionsRef.value = {
        enabled: true,
        clap: true,
        readLater: false,
        maxClaps: 20,
        showCounts: true,
      }
      const store = useNavigationStore()

      expect(store.navigationItems.map((item) => item.path)).not.toContain('/read-later')
    })

    it('should hide the module generator entry when module generation is disabled', () => {
      moduleGenerationRef.value = false
      const store = useNavigationStore()

      const paths = store.navigationItems.map((item) => item.path)
      expect(paths).not.toContain('/module-generator')
      expect(paths).toContain('/modules')
    })
  })

  describe('setActiveItem', () => {
    it('should set active item', () => {
      const store = useNavigationStore()

      store.setActiveItem('/dashboard')

      expect(store.activeItem).toBe('/dashboard')
    })

    it('should update active navigation item getter', () => {
      const store = useNavigationStore()

      store.setActiveItem('/dashboard')

      expect(store.activeNavigationItem).toEqual({
        path: '/dashboard',
        label: 'Dashboard',
        icon: 'chart-bars',
        permission: 'admin',
      })
    })

    it('should return undefined for non-existent active item', () => {
      const store = useNavigationStore()

      store.setActiveItem('/non-existent')

      expect(store.activeNavigationItem).toBeUndefined()
    })
  })

  describe('toggleSidebar', () => {
    it('should toggle sidebar collapsed state', () => {
      const store = useNavigationStore()

      expect(store.sidebarCollapsed).toBe(false)

      store.toggleSidebar()

      expect(store.sidebarCollapsed).toBe(true)

      store.toggleSidebar()

      expect(store.sidebarCollapsed).toBe(false)
    })

    it('should persist sidebar state to localStorage', async () => {
      const store = useNavigationStore()
      const setItemSpy = vi.spyOn(Storage.prototype, 'setItem')

      store.toggleSidebar()

      // Wait for watch to trigger
      await new Promise((resolve) => setTimeout(resolve, 0))

      expect(setItemSpy).toHaveBeenCalledWith('sidebarCollapsed', 'true')
    })
  })

  describe('setSidebarCollapsed', () => {
    it('should set sidebar collapsed to true', () => {
      const store = useNavigationStore()

      store.setSidebarCollapsed(true)

      expect(store.sidebarCollapsed).toBe(true)
    })

    it('should set sidebar collapsed to false', () => {
      const store = useNavigationStore()
      store.sidebarCollapsed = true

      store.setSidebarCollapsed(false)

      expect(store.sidebarCollapsed).toBe(false)
    })

    it('should persist sidebar state to localStorage', async () => {
      const store = useNavigationStore()
      const setItemSpy = vi.spyOn(Storage.prototype, 'setItem')

      store.setSidebarCollapsed(true)

      // Wait for watch to trigger
      await new Promise((resolve) => setTimeout(resolve, 0))

      expect(setItemSpy).toHaveBeenCalledWith('sidebarCollapsed', 'true')
    })
  })

  describe('mobile menu', () => {
    it('should toggle mobile menu open state', () => {
      const store = useNavigationStore()

      expect(store.isMobileMenuOpen).toBe(false)

      store.toggleMobileMenu()

      expect(store.isMobileMenuOpen).toBe(true)

      store.toggleMobileMenu()

      expect(store.isMobileMenuOpen).toBe(false)
    })

    it('should close mobile menu', () => {
      const store = useNavigationStore()
      store.isMobileMenuOpen = true

      store.closeMobileMenu()

      expect(store.isMobileMenuOpen).toBe(false)
    })

    it('should not persist mobile menu state to localStorage', () => {
      const store = useNavigationStore()
      const setItemSpy = vi.spyOn(Storage.prototype, 'setItem')

      store.toggleMobileMenu()

      // Should only have sidebarCollapsed set, not mobile menu
      expect(setItemSpy).not.toHaveBeenCalledWith('isMobileMenuOpen', expect.any(String))
    })
  })
})
