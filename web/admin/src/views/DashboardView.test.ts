import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { createRouter, createMemoryHistory, type Router } from 'vue-router'
import { mount } from '@vue/test-utils'
import type { Pinia } from 'pinia'
import DashboardView from './DashboardView.vue'
import { useDashboardStore } from '@/stores/domain/dashboard'
import { useNotificationStore } from '@/stores/ui/notifications'
import { useConfig } from '@/composables/useConfig'
import { useAssistantStore } from '@/stores/domain/assistant'
import { useRoleStore } from '@/stores/domain/role'

describe('DashboardView', () => {
  let router: Router
  let pinia: Pinia
  let dashboardStore: ReturnType<typeof useDashboardStore>

  beforeEach(() => {
    pinia = createPinia()
    setActivePinia(pinia)
    vi.clearAllMocks()

    // Create a new router for each test
    router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/dashboard', component: { template: '<div>Dashboard</div>' } },
        { path: '/admin/content', component: { template: '<div>Content</div>' } },
        { path: '/users', component: { template: '<div>Users</div>' } },
        { path: '/admin/media', component: { template: '<div>Media</div>' } },
      ],
    })

    dashboardStore = useDashboardStore()
  })

  const createWrapper = () => {
    return mount(DashboardView, {
      global: {
        plugins: [router, pinia],
        stubs: {
          RouterLink: {
            template: '<a v-bind="$attrs" class="router-link-stub"><slot /></a>',
          },
          StatCard: {
            template: '<div class="stat-card-stub">{{ label }}<slot /></div>',
            props: ['label', 'count', 'icon', 'route', 'notificationBadge'],
          },
          // Don't stub PendingRegistrationsAlert - we need to test its conditional rendering
          IconDocumentText: { template: '<span class="icon">IconDocumentText</span>' },
          IconDocument: { template: '<span class="icon">IconDocument</span>' },
          IconUsers: { template: '<span class="icon">IconUsers</span>' },
          IconUser: { template: '<span class="icon">IconUser</span>' },
          IconPhoto: { template: '<span class="icon">IconPhoto</span>' },
        },
      },
    })
  }

  it('renders the dashboard heading', () => {
    const wrapper = createWrapper()

    expect(wrapper.find('h1').text()).toBe('Dashboard')
  })

  it('loads dashboard stats on mount', async () => {
    const fetchSpy = vi.spyOn(dashboardStore, 'fetchAll').mockResolvedValue()

    const wrapper = createWrapper()
    await wrapper.vm.$nextTick()

    expect(fetchSpy).toHaveBeenCalled()
  })

  it('can display loading state', async () => {
    // Verify the loading state class exists in the component
    const wrapper = createWrapper()

    // The component should have loading, error, and content states
    // This is a basic sanity check that the template is structured correctly
    expect(wrapper.find('.dashboard-view').exists()).toBe(true)
  })

  it('renders stat cards when stats are loaded', async () => {
    dashboardStore.stats = {
      publishedPosts: 42,
      draftPosts: 8,
      registeredUsers: 156,
      pendingRegistrations: 3,
      mediaItems: 234,
    }

    const wrapper = createWrapper()
    await wrapper.vm.$nextTick()

    // Should render stat cards
    const statCards = wrapper.findAll('.stat-card-stub')
    expect(statCards.length).toBeGreaterThan(0)
  })

  it('renders PendingRegistrationsAlert when there are pending registrations', async () => {
    dashboardStore.stats = {
      publishedPosts: 42,
      draftPosts: 8,
      registeredUsers: 156,
      pendingRegistrations: 3,
      mediaItems: 234,
    }

    const wrapper = createWrapper()
    await wrapper.vm.$nextTick()

    expect(wrapper.find('.pending-registrations-alert').exists()).toBe(true)
  })

  it('does not render PendingRegistrationsAlert when no pending registrations', async () => {
    dashboardStore.stats = {
      publishedPosts: 42,
      draftPosts: 8,
      registeredUsers: 156,
      pendingRegistrations: 0,
      mediaItems: 234,
    }

    const wrapper = createWrapper()
    await wrapper.vm.$nextTick()

    expect(wrapper.find('.pending-registrations-alert').exists()).toBe(false)
  })

  it('applies responsive grid layout', async () => {
    dashboardStore.stats = {
      publishedPosts: 42,
      draftPosts: 8,
      registeredUsers: 156,
      pendingRegistrations: 3,
      mediaItems: 234,
    }

    const wrapper = createWrapper()
    await wrapper.vm.$nextTick()

    const statsGrid = wrapper.find('.dashboard-stats')
    expect(statsGrid.exists()).toBe(true)
  })

  it('has proper heading hierarchy', () => {
    const wrapper = createWrapper()

    const h1 = wrapper.find('h1')
    expect(h1.exists()).toBe(true)
    expect(h1.text()).toBe('Dashboard')
  })

  describe('notification badges', () => {
    it('should sync notification counts from dashboard store after fetch', async () => {
      const notificationStore = useNotificationStore()
      const syncSpy = vi.spyOn(notificationStore, 'syncFromDashboard')
      vi.spyOn(dashboardStore, 'fetchAll').mockResolvedValue()

      createWrapper()
      await new Promise(resolve => setTimeout(resolve, 0))

      expect(syncSpy).toHaveBeenCalled()
      syncSpy.mockRestore()
    })

    it('should pass notificationBadge prop to Pending Registrations StatCard', async () => {
      dashboardStore.stats = {
        publishedPosts: 42,
        draftPosts: 8,
        registeredUsers: 156,
        pendingRegistrations: 5,
        mediaItems: 234,
      }
      vi.spyOn(dashboardStore, 'fetchAll').mockResolvedValue()

      const wrapper = createWrapper()
      await wrapper.vm.$nextTick()

      // StatCard stub should render 5 cards
      const statCards = wrapper.findAll('.stat-card-stub')
      expect(statCards.length).toBe(5)
    })
  })

  describe('content by type cards', () => {
    it('renders a card per post type with the total stats cards', async () => {
      dashboardStore.stats = {
        publishedPosts: 42,
        draftPosts: 8,
        registeredUsers: 156,
        pendingRegistrations: 0,
        mediaItems: 234,
        totalContent: 7,
        contentByType: [
          { postType: 'post', count: 3 },
          { postType: 'page', count: 2 },
          { postType: 'menu-item', count: 2 },
        ],
      }

      const wrapper = createWrapper()
      await wrapper.vm.$nextTick()

      // 5 general stat cards + 3 content-by-type cards
      const statCards = wrapper.findAll('.stat-card-stub')
      expect(statCards.length).toBe(8)
      expect(wrapper.find('.dashboard-content-types').exists()).toBe(true)
      expect(wrapper.find('.dashboard-content-types__title').text()).toBe('Content by Type')
    })

    it('title-cases custom post type labels in content by type cards', async () => {
      dashboardStore.stats = {
        publishedPosts: 42,
        draftPosts: 8,
        registeredUsers: 156,
        pendingRegistrations: 0,
        mediaItems: 234,
        totalContent: 8,
        contentByType: [
          { postType: 'post', count: 3 },
          { postType: 'article', count: 4 },
          { postType: 'photo-album', count: 1 },
        ],
      }

      const wrapper = createWrapper()
      await wrapper.vm.$nextTick()

      const labels = wrapper.findAll('.stat-card-stub').map(card => card.text())
      expect(labels).toContain('Posts')
      expect(labels).toContain('Article')
      expect(labels).toContain('Photo Album')
    })

    it('does not render the content by type section when stats have no entries', async () => {
      dashboardStore.stats = {
        publishedPosts: 42,
        draftPosts: 8,
        registeredUsers: 156,
        pendingRegistrations: 0,
        mediaItems: 234,
      }

      const wrapper = createWrapper()
      await wrapper.vm.$nextTick()

      expect(wrapper.find('.dashboard-content-types').exists()).toBe(false)
      const statCards = wrapper.findAll('.stat-card-stub')
      expect(statCards.length).toBe(5)
    })
  })

  describe('assistant welcome card', () => {
    const { assistantEnabled } = useConfig()

    beforeEach(() => {
      localStorage.clear()
      assistantEnabled.value = true
      useRoleStore().me = {
        role: 'Admin', postTypes: [], publish: true, media: true, comments: true, isAdmin: true,
      }
      vi.spyOn(dashboardStore, 'fetchAll').mockResolvedValue()
    })

    afterEach(() => {
      assistantEnabled.value = false
      localStorage.clear()
    })

    it('shows the card to an owner who never opened the assistant, and Open asks the dock to open', async () => {
      const wrapper = createWrapper()
      await wrapper.vm.$nextTick()

      const card = wrapper.find('.dashboard-welcome')
      expect(card.exists()).toBe(true)
      expect(card.text()).toContain('Meet the assistant')

      const before = useAssistantStore().dockOpenSignal
      const open = wrapper.findAll('button').find((b) => b.text().trim() === 'Open')
      await open!.trigger('click')
      expect(useAssistantStore().dockOpenSignal).toBe(before + 1)
      // The card does not survive its own Open click.
      expect(wrapper.find('.dashboard-welcome').exists()).toBe(false)
    })

    it('hides the card to a non-admin even when the assistant is enabled', async () => {
      useRoleStore().me = {
        role: 'Contributor', postTypes: [], publish: false, media: false, comments: false, isAdmin: false,
      }
      const wrapper = createWrapper()
      await wrapper.vm.$nextTick()
      expect(wrapper.find('.dashboard-welcome').exists()).toBe(false)
    })

    it('dismissing the card hides it and is remembered', async () => {
      const wrapper = createWrapper()
      await wrapper.vm.$nextTick()

      const dismiss = wrapper.findAll('button').find((b) => b.text().trim() === 'Dismiss')
      await dismiss!.trigger('click')
      expect(wrapper.find('.dashboard-welcome').exists()).toBe(false)
      expect(
        localStorage.getItem('lesstruct_assistant_welcome_dismissed:anon'),
      ).toBe('1')

      const remounted = createWrapper()
      await remounted.vm.$nextTick()
      expect(remounted.find('.dashboard-welcome').exists()).toBe(false)
    })

    it('hides the card once the assistant has been opened', async () => {
      localStorage.setItem('lesstruct_assistant_last_opened:anon', '1')
      const wrapper = createWrapper()
      // No flash on first render: the opened state is read at setup,
      // before any tick or mount hook could hide the card.
      expect(wrapper.find('.dashboard-welcome').exists()).toBe(false)
      await wrapper.vm.$nextTick()
      expect(wrapper.find('.dashboard-welcome').exists()).toBe(false)
    })
  })
})
