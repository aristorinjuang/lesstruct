import { describe, it, expect } from 'vitest'
import { mount } from '@vue/test-utils'
import ToolTrace from './ToolTrace.vue'

describe('ToolTrace', () => {
  it('expanded entries show duration and outcome', async () => {
    const wrapper = mount(ToolTrace, {
      props: {
        trace: [
          { kind: 'tool', tool: 'site.summary', text: 'Called site.summary', durationMs: 1200, status: 'ok' },
          { kind: 'tool', tool: 'theme.list', text: 'Called theme.list', durationMs: 50, status: 'failed' },
        ],
      },
    })
    await wrapper.find('.ast-trace__toggle').trigger('click')
    expect(wrapper.text()).toContain('1.2s')
    expect(wrapper.text()).toContain('Worked')
    expect(wrapper.text()).toContain('50ms')
    expect(wrapper.text()).toContain('Did not work')
    // Tool names stay internal: the trace reads in plain words.
    expect(wrapper.text()).toContain('Checked your site')
    expect(wrapper.text()).toContain('Checked your themes')
    expect(wrapper.text()).not.toContain('site.summary')
    expect(wrapper.text()).not.toContain('theme.list')
  })
})
