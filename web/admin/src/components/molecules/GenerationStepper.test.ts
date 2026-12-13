import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import GenerationStepper from './GenerationStepper.vue'

describe('GenerationStepper', () => {
  const cases = [
    {
      name: 'drafting',
      props: { kind: 'generator' as const, stage: 'drafting', attempt: 0, state: 'running' },
      want: ['active', 'pending', 'pending', 'pending'],
    },
    {
      name: 'validating first pass',
      props: { kind: 'generator' as const, stage: 'validating', attempt: 0, state: 'running' },
      want: ['done', 'active', 'pending', 'pending'],
    },
    {
      name: 'repairing attempt 1',
      props: { kind: 'generator' as const, stage: 'repairing', attempt: 1, state: 'running' },
      want: ['done', 'done', 'active', 'pending'],
      wantText: 'attempt 1 of 2',
    },
    {
      name: 'validating after repair',
      props: { kind: 'generator' as const, stage: 'validating', attempt: 1, state: 'running' },
      want: ['done', 'active', 'done', 'pending'],
      wantText: 're-checking after repair 1',
    },
    {
      name: 'installing without repair skips repairing',
      props: { kind: 'generator' as const, stage: 'installing', attempt: 0, state: 'running' },
      want: ['done', 'done', 'skipped', 'active'],
      wantText: 'not needed',
    },
    {
      name: 'installing after repair',
      props: { kind: 'generator' as const, stage: 'installing', attempt: 2, state: 'running' },
      want: ['done', 'done', 'done', 'active'],
    },
    {
      name: 'succeeded ticks every step',
      props: { kind: 'generator' as const, stage: undefined, attempt: 0, state: 'succeeded' },
      want: ['done', 'done', 'done', 'done'],
    },
    {
      name: 'build compiling',
      props: { kind: 'build' as const, stage: 'compiling', attempt: 0, state: 'running' },
      want: ['active', 'pending'],
    },
    {
      name: 'build installing',
      props: { kind: 'build' as const, stage: 'installing', attempt: 0, state: 'running' },
      want: ['done', 'active'],
    },
  ]

  for (const tt of cases) {
    it(tt.name, () => {
      const wrapper = mount(GenerationStepper, { props: tt.props })
      const states = wrapper
        .findAll('.generation-stepper__step')
        .map((s) => s.attributes('data-state'))
      expect(states).toEqual(tt.want)
      if (tt.wantText) {
        expect(wrapper.text()).toContain(tt.wantText)
      }
    })
  }

  it('shows an unknown stage as plain text', () => {
    const wrapper = mount(GenerationStepper, {
      props: { kind: 'generator', stage: 'polishing', attempt: 0, state: 'running' },
    })
    expect(wrapper.find('.generation-stepper__step').exists()).toBe(false)
    expect(wrapper.text()).toContain('polishing')
  })
})
