import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia, type Pinia } from 'pinia'
import { createRouter, createMemoryHistory } from 'vue-router'
import GenerationIndicator from './GenerationIndicator.vue'
import { useGenerationJobsStore } from '@/stores/ui/generationJobs'
import type { GenerationJob } from '@/types/generationJob'

function job(partial: Partial<GenerationJob>): GenerationJob {
  return {
    kind: 'module_generate',
    state: 'running',
    attempt: 0,
    createdAt: new Date().toISOString(),
    budgetSeconds: 300,
    ...partial,
  }
}

describe('GenerationIndicator', () => {
  let pinia: Pinia

  beforeEach(() => {
    vi.useFakeTimers()
    pinia = createPinia()
    setActivePinia(pinia)
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  const createWrapper = () => {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/module-generator', component: { template: '<div>Module</div>' } },
        { path: '/plugin-generator', component: { template: '<div>Plugin</div>' } },
        { path: '/theme-generator', component: { template: '<div>Theme</div>' } },
      ],
    })
    return mount(GenerationIndicator, { global: { plugins: [pinia, router] } })
  }

  it('hidden when idle', () => {
    const wrapper = createWrapper()
    expect(wrapper.find('button').exists()).toBe(false)
  })

  it('shows the active chip with elapsed time', () => {
    const jobs = useGenerationJobsStore()
    jobs.active = {
      modgen: {
        key: 'modgen',
        jobId: 'abc123',
        startPath: '/api/v1/modgen/generate',
        statusPath: '/api/v1/modgen/generate/status/abc123',
        job: job({ stage: 'drafting' }),
        queue: null,
        failures: 0,
      },
    }
    const wrapper = createWrapper()
    expect(wrapper.text()).toContain('Generating module…')
  })

  it('shows a success notice for eight seconds', async () => {
    const jobs = useGenerationJobsStore()
    jobs.recent = {
      key: 'modgen',
      job: job({ state: 'succeeded' }),
      resultName: 'forum',
      at: Date.now(),
    }
    const wrapper = createWrapper()
    expect(wrapper.text()).toContain('Module forum is ready — View')
    await vi.advanceTimersByTimeAsync(9000)
    expect(wrapper.find('button').exists()).toBe(false)
  })

  it('opens the oldest active job generator on click', async () => {
    const jobs = useGenerationJobsStore()
    jobs.active = {
      themegen: {
        key: 'themegen',
        jobId: '1111111111111111',
        startPath: '/api/v1/themegen/generate',
        statusPath: '/api/v1/themegen/generate/status/111',
        job: job({ createdAt: '2026-12-13T10:05:00Z' }),
        queue: null,
        failures: 0,
      },
      modgen: {
        key: 'modgen',
        jobId: '2222222222222222',
        startPath: '/api/v1/modgen/generate',
        statusPath: '/api/v1/modgen/generate/status/222',
        job: job({ createdAt: '2026-12-13T10:00:00Z' }),
        queue: null,
        failures: 0,
      },
    }
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: '/module-generator', component: { template: '<div>Module</div>' } },
        { path: '/theme-generator', component: { template: '<div>Theme</div>' } },
      ],
    })
    await router.push('/')
    const wrapper = mount(GenerationIndicator, { global: { plugins: [pinia, router] } })
    await wrapper.find('button').trigger('click')
    await vi.waitFor(() => {
      expect(router.currentRoute.value.path).toBe('/module-generator')
    })
  })

  it('falls back gracefully for an unknown job key', () => {
    const jobs = useGenerationJobsStore()
    jobs.active = {
      bogus: {
        key: 'bogus',
        jobId: 'abc123',
        startPath: '/api/v1/modgen/generate',
        statusPath: '/api/v1/modgen/generate/status/abc123',
        job: job({ stage: 'drafting' }),
        queue: null,
        failures: 0,
      },
    } as never
    const wrapper = createWrapper()
    expect(wrapper.text()).toContain('Generating generation…')
  })

  it('shows a failure notice', () => {
    const jobs = useGenerationJobsStore()
    jobs.recent = {
      key: 'themegen',
      job: job({ state: 'failed' }),
      resultName: null,
      at: Date.now(),
    }
    const wrapper = createWrapper()
    expect(wrapper.text()).toContain('Theme generation failed — View details')
  })
})
