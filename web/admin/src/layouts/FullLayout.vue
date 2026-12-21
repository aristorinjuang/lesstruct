<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, onUnmounted, watch } from 'vue'
import { useRoute, RouterView } from 'vue-router'
import { useNavigation } from '@/composables/useNavigation'
import { useAuth } from '@/composables/useAuth'
import { useRoleStore } from '@/stores/domain/role'
import Sidebar from '@/components/organisms/Sidebar.vue'
import Header from '@/components/organisms/Header.vue'
import BottomNav from '@/components/organisms/BottomNav.vue'

// The dock (and the whole assistant surface) loads as its own chunk
// after first paint instead of weighing down the entry bundle.
const AssistantDock = defineAsyncComponent(
  () => import('@/components/organisms/assistant/AssistantDock.vue'),
)
import { useContentStore } from '@/stores/domain/content'
import { useGenerationJobsStore } from '@/stores/ui/generationJobs'

const route = useRoute()
const { updateActiveItem, closeMobileMenu, sidebarCollapsed } = useNavigation()
const contentStore = useContentStore()
const { role } = useAuth()
const roleStore = useRoleStore()

// The dock serves administrators only; mounting it is what fetches
// its chunk, so the gate lives here, before the async component.
const isAdmin = computed(() => {
  if (roleStore.me) return roleStore.me.isAdmin
  return role.value?.toLowerCase() === 'admin'
})

// Update active navigation item when route changes
watch(
  () => route.path,
  () => {
    updateActiveItem()
    // Close mobile menu on route change
    closeMobileMenu()
  },
  { immediate: true },
)

// Handle escape key to close mobile menu
function handleEscape(event: KeyboardEvent) {
  if (event.key === 'Escape') {
    closeMobileMenu()
  }
}

onMounted(() => {
  useGenerationJobsStore().restore()
  document.addEventListener('keydown', handleEscape)
  // Eagerly fetch post types so sidebar navigation shows custom types on first load
  contentStore.fetchPostTypes().catch(() => {
    // Silently fail — sidebar just won't show custom types
  })
})

onUnmounted(() => {
  document.removeEventListener('keydown', handleEscape)
})
</script>

<template>
  <div class="full-layout">
    <!-- Skip to content link for accessibility -->
    <a href="#main-content" class="skip-to-content"> Skip to main content </a>

    <Header />
    <div class="full-layout__container">
      <Sidebar />
      <main
        id="main-content"
        class="full-layout__main"
        :class="{ 'full-layout__main--sidebar-collapsed': sidebarCollapsed }"
        tabindex="-1"
      >
        <RouterView :key="route.fullPath" />
      </main>
    </div>

    <!-- Bottom navigation for mobile -->
    <BottomNav />

    <!-- Assistant dock: mounts (and downloads its chunk) only for administrators -->
    <AssistantDock v-if="isAdmin" />
  </div>
</template>

<style scoped>
.skip-to-content {
  position: absolute;
  top: -40px;
  left: 0;
  background-color: var(--brand-primary);
  color: var(--brand-dark-1);
  padding: 8px 16px;
  text-decoration: none;
  z-index: 100;
  border-radius: 0 0 4px 0;
  font-weight: 500;
  transition: top 0.3s ease;
}

.skip-to-content:focus {
  top: 0;
  outline: 2px solid var(--brand-primary);
  outline-offset: 2px;
}

.full-layout {
  display: flex;
  flex-direction: column;
  min-height: 100vh;
  background-color: var(--brand-light-1);
  padding-top: 64px;
}

.full-layout__container {
  display: flex;
  flex: 1;
  position: relative;
}

.full-layout__main {
  flex: 1;
  padding: 1.5rem;
  overflow-y: auto;
  margin-left: 256px;
  transition:
    margin-left 0.3s ease,
    width 0.3s ease;
  width: calc(100% - 256px);
}

/* Desktop - sidebar always visible */
@media (min-width: 1024px) {
  .full-layout__main--sidebar-collapsed {
    margin-left: 64px;
    width: calc(100% - 64px);
  }
}

/* Tablet - sidebar collapsed by default (64px) */
@media (min-width: 768px) and (max-width: 1023px) {
  .full-layout__main {
    margin-left: 64px;
    width: calc(100% - 64px);
  }

  .full-layout__main--sidebar-collapsed {
    margin-left: 64px;
    width: calc(100% - 64px);
  }
}

/* Mobile - sidebar hidden by default */
@media (max-width: 767px) {
  .full-layout__main {
    margin-left: 0;
    width: 100%;
    padding: 1rem;
    padding-bottom: 80px; /* Extra padding for bottom navigation */
  }
}
</style>
