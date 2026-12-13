<script setup lang="ts">
import { computed } from 'vue'

interface Props {
  kind: 'generator' | 'build'
  stage?: string
  attempt?: number
  state?: string
}

const props = withDefaults(defineProps<Props>(), {
  stage: undefined,
  attempt: 0,
  state: 'running',
})

type StepState = 'done' | 'active' | 'pending' | 'skipped'

interface Step {
  label: string
  state: StepState
}

const knownStage = computed(() =>
  ['drafting', 'validating', 'repairing', 'installing', 'compiling'].includes(props.stage ?? ''),
)

const stageLabel = computed(() => {
  switch (props.stage) {
    case 'drafting':
      return 'Drafting'
    case 'validating':
      return 'Validating'
    case 'repairing':
      return 'Repairing'
    case 'installing':
      return 'Installing'
    case 'compiling':
      return 'Compiling'
    default:
      return props.stage
  }
})

const steps = computed<Step[]>(() => {
  const attempt = props.attempt ?? 0
  if (props.kind === 'build') {
    if (props.state === 'succeeded') {
      return [
        { label: 'Compiling', state: 'done' },
        { label: 'Installing', state: 'done' },
      ]
    }
    return [
      { label: 'Compiling', state: props.stage === 'installing' ? 'done' : 'active' },
      { label: 'Installing', state: props.stage === 'installing' ? 'active' : 'pending' },
    ]
  }

  const generatorSteps: Step[] = [
    { label: 'Drafting', state: 'pending' },
    { label: 'Validating', state: 'pending' },
    { label: 'Repairing', state: 'pending' },
    { label: 'Installing', state: 'pending' },
  ]
  if (props.state === 'succeeded') {
    return generatorSteps.map((s) => ({ ...s, state: 'done' as StepState }))
  }
  switch (props.stage) {
    case 'drafting':
      generatorSteps[0]!.state = 'active'
      break
    case 'validating':
      generatorSteps[0]!.state = 'done'
      generatorSteps[1]!.state = 'active'
      if (attempt > 0) {
        generatorSteps[1]!.label = `Validating (re-checking after repair ${attempt})`
        generatorSteps[2]!.state = 'done'
      }
      break
    case 'repairing':
      generatorSteps[0]!.state = 'done'
      generatorSteps[1]!.state = 'done'
      generatorSteps[2]!.state = 'active'
      generatorSteps[2]!.label = `Repairing (attempt ${attempt} of 2)`
      break
    case 'installing':
      generatorSteps[0]!.state = 'done'
      generatorSteps[1]!.state = 'done'
      generatorSteps[2]!.state = attempt > 0 ? 'done' : 'skipped'
      if (attempt === 0) generatorSteps[2]!.label = 'Repairing (not needed)'
      generatorSteps[3]!.state = 'active'
      break
    default:
      break
  }
  return generatorSteps
})
</script>

<template>
  <div>
    <ol v-if="knownStage || state === 'succeeded'" class="generation-stepper">
      <li
        v-for="step in steps"
        :key="step.label"
        class="generation-stepper__step"
        :data-state="step.state"
        :aria-current="step.state === 'active' ? 'step' : undefined"
      >
        <span class="generation-stepper__marker" aria-hidden="true">{{
          step.state === 'done' ? '✓' : step.state === 'active' ? '●' : '○'
        }}</span>
        <span>{{ step.label }}</span>
      </li>
    </ol>
    <p v-else-if="stageLabel" class="generation-stepper__unknown">{{ stageLabel }}</p>
  </div>
</template>

<style scoped>
.generation-stepper {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 0.375rem;
}
.generation-stepper__step {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  color: var(--color-text-muted, #6b7280);
  font-size: 0.9rem;
}
.generation-stepper__step[data-state='active'] {
  color: var(--color-text);
  font-weight: 600;
}
.generation-stepper__step[data-state='done'] {
  color: var(--color-text);
}
.generation-stepper__step[data-state='skipped'] {
  font-style: italic;
}
.generation-stepper__marker {
  width: 1rem;
  text-align: center;
  flex-shrink: 0;
}
.generation-stepper__unknown {
  color: var(--color-text-muted, #6b7280);
  font-size: 0.9rem;
  margin: 0;
}
</style>
