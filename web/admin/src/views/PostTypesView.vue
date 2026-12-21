<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import Button from '@/components/atoms/Button.vue'
import InputText from '@/components/atoms/InputText.vue'
import Select from '@/components/atoms/Select.vue'
import SwitchToggle from '@/components/atoms/SwitchToggle.vue'
import FormField from '@/components/molecules/FormField.vue'
import Toast from '@/components/molecules/Toast.vue'
import ConfirmationDialog from '@/components/organisms/ConfirmationDialog.vue'
import { useConfirmationDialog } from '@/composables/useConfirmationDialog'
import { usePostTypesStore, type PostTypePayload } from '@/stores/domain/posttypes'
import { useContentStore } from '@/stores/domain/content'
import type { ApiError } from '@/utils/request'
import type { PostType } from '@/types/posttype'
import type { FieldSchema, FieldType } from '@/types/customfield'

interface FieldDraft {
  name: string
  slug: string
  type: FieldType
  required: boolean
  optionsText: string
  // The field as loaded, carried with the row so renaming its key still
  // merges its bounds back instead of dropping them.
  original?: FieldSchema
}

const SUPPORT_OPTIONS = ['title', 'content', 'tags', 'featured_image', 'excerpt']

const FIELD_TYPES: FieldType[] = [
  'text',
  'textarea',
  'number',
  'date',
  'datetime',
  'email',
  'url',
  'select',
  'checkbox',
  'multiselect',
  'list',
  'gallery',
]

const store = usePostTypesStore()
const contentStore = useContentStore()
const { confirmationDialog, showDialog, handleConfirm, handleCancel } = useConfirmationDialog()

const isLoading = ref(true)
const isSaving = ref(false)
const isMounted = ref(true)

const formVisible = ref(false)
const runtimeDisabled = ref(false)
const editingSlug = ref<string | null>(null)
const formName = ref('')
const formSlug = ref('')
const formDescription = ref('')
const formSupports = ref<string[]>(['title', 'content'])
const formHidden = ref(false)
const fieldRows = ref<FieldDraft[]>([])
const preservedSystemFields = ref<FieldSchema[]>([])
// The definition as loaded for editing: the form only edits a subset of
// its attributes (name, description, supports, hidden, and each field's
// key/label/type/required/options), so the rest (the Indonesian
// overrides, field bounds) is merged back by slug on save instead of
// being dropped by the PUT replacement.
const loadedType = ref<PostType | null>(null)

// Toast state (mirrors the other admin views)
const toastMessage = ref('')
const toastType = ref<'success' | 'error'>('success')
const toastVisible = ref(false)
const toastKey = ref(0)

function displayToast(message: string, type: 'success' | 'error' = 'success') {
  toastMessage.value = message
  toastType.value = type
  toastKey.value++
  toastVisible.value = true
}

function errorMessage(err: unknown): string {
  return err instanceof Error ? err.message : 'Something went wrong'
}

function isRuntimeDisabledError(err: unknown): boolean {
  return (err as ApiError)?.code === 'post_type_runtime_disabled'
}

// handleWriteError swaps the create form for a notice when the edition
// did not wire the runtime store, instead of repeating a doomed attempt.
function handleWriteError(err: unknown) {
  if (isRuntimeDisabledError(err)) {
    runtimeDisabled.value = true
    formVisible.value = false
    return
  }
  if (isMounted.value) displayToast(errorMessage(err), 'error')
}

// refreshContentTypes keeps the sidebar and editor type lists in step
// with a create or delete; a failed refresh must not mask the save.
async function refreshContentTypes() {
  try {
    await contentStore.fetchPostTypes()
  } catch {
    // The post type list itself already refreshed through load().
  }
}

async function load() {
  isLoading.value = true
  try {
    await store.fetchPostTypes()
  } catch (err) {
    if (isMounted.value) displayToast(errorMessage(err), 'error')
  } finally {
    isLoading.value = false
  }
}

function fieldTypeOptions() {
  return FIELD_TYPES.map((type) => ({ value: type, label: type }))
}

function draftFromField(field: FieldSchema): FieldDraft {
  return {
    name: field.name,
    slug: field.slug,
    type: field.type,
    required: field.required ?? false,
    optionsText: (field.options ?? []).join('\n'),
    original: { ...field },
  }
}

function resetForm() {
  editingSlug.value = null
  formName.value = ''
  formSlug.value = ''
  formDescription.value = ''
  formSupports.value = ['title', 'content']
  formHidden.value = false
  fieldRows.value = []
  preservedSystemFields.value = []
  loadedType.value = null
}

function startCreate() {
  resetForm()
  formVisible.value = true
}

function startEdit(pt: PostType) {
  editingSlug.value = pt.slug
  formName.value = pt.name
  formSlug.value = pt.slug
  formDescription.value = pt.description ?? ''
  formSupports.value = [...pt.supports]
  formHidden.value = pt.hidden ?? false
  fieldRows.value = (pt.fields ?? []).map(draftFromField)
  preservedSystemFields.value = pt.systemFields ?? []
  loadedType.value = {
    ...pt,
    supports: [...pt.supports],
    fields: (pt.fields ?? []).map((field) => ({ ...field })),
    systemFields: pt.systemFields ?? [],
  }
  formVisible.value = true
}

function addField() {
  fieldRows.value.push({ name: '', slug: '', type: 'text', required: false, optionsText: '' })
}

function removeField(index: number) {
  fieldRows.value.splice(index, 1)
}

function isRuntime(pt: PostType): boolean {
  return pt.source === 'runtime'
}

function buildPayload(): PostTypePayload {
  const originalBySlug = new Map(
    (loadedType.value?.fields ?? []).map((field) => [field.slug, field]),
  )
  const fields: FieldSchema[] = fieldRows.value.map((row) => {
    const original = row.original ?? originalBySlug.get(row.slug.trim())
    const field: FieldSchema = original ? { ...original } : { name: '', slug: '', type: row.type, required: false }
    if (original?.options) field.options = [...original.options]
    field.name = row.name.trim()
    field.slug = row.slug.trim()
    field.type = row.type
    field.required = row.required
    if (row.type === 'select' || row.type === 'multiselect') {
      field.options = row.optionsText
        .split('\n')
        .map((opt) => opt.trim())
        .filter((opt) => opt !== '')
    } else {
      delete field.options
    }
    if (row.type !== 'number') {
      delete field.min
      delete field.max
    }
    if (row.type !== 'text' && row.type !== 'textarea' && row.type !== 'list') {
      delete field.maxLength
    }
    if (row.type !== 'list' && row.type !== 'gallery') {
      delete field.maxItems
    }
    return field
  })
  return {
    name: formName.value.trim(),
    slug: formSlug.value.trim(),
    description: formDescription.value.trim(),
    name_id: loadedType.value?.name_id,
    description_id: loadedType.value?.description_id,
    supports: [...formSupports.value],
    fields,
    systemFields: preservedSystemFields.value,
    hidden: formHidden.value,
  }
}

async function save() {
  isSaving.value = true
  try {
    const payload = buildPayload()
    if (editingSlug.value) {
      await store.updatePostType(editingSlug.value, payload)
      displayToast(`Post type ${payload.name} updated`)
    } else {
      await store.createPostType(payload)
      displayToast(`Post type ${payload.name} created`)
    }
    formVisible.value = false
    resetForm()
    await refreshContentTypes()
    await load()
  } catch (err) {
    handleWriteError(err)
  } finally {
    isSaving.value = false
  }
}

async function performDelete(slug: string) {
  try {
    await store.deletePostType(slug)
    if (isMounted.value) displayToast(`Post type ${slug} deleted`)
    await refreshContentTypes()
    await load()
  } catch (err) {
    handleWriteError(err)
  }
}

function askDelete(pt: PostType) {
  const count = store.contentCounts[pt.slug]
  if (count === null || count === undefined) {
    // Hidden types are excluded from the dashboard stats by design, so
    // their count stays unknown here rather than failing to load.
    if (pt.hidden) {
      displayToast(
        'This post type is hidden, so its content count is not available. Unhide it first, then delete it.',
        'error',
      )
      return
    }
    displayToast('The content count for this type could not be loaded, so delete is blocked.', 'error')
    return
  }
  if (count > 0) {
    displayToast(
      `Delete is blocked while content of this type exists (${count} item(s)).`,
      'error',
    )
    return
  }
  showDialog(
    'Delete post type',
    `Delete "${pt.name}" (${pt.slug})? The type and its ${pt.fields?.length ?? 0} field(s) will be gone. If config.toml still names this slug in a [[role]] or [reactions] block, the delete is refused until that reference is removed and the site is restarted.`,
    'Delete type',
    (slug) => {
      void performDelete(slug)
    },
    pt.slug,
  )
}

function contentCount(slug: string): string {
  const count = store.contentCounts[slug]
  if (count !== null && count !== undefined) return String(count)
  // Hidden types have no dashboard count by design; say so instead of
  // showing the unknown-count dash.
  return store.postTypes.find((pt) => pt.slug === slug)?.hidden ? 'Hidden' : '—'
}

onMounted(() => {
  load()
})

onUnmounted(() => {
  isMounted.value = false
})
</script>

<template>
  <div class="post-types-view">
    <header class="page-header--stacked">
      <h1 class="page-title">Post Types</h1>
      <p class="page-subtitle">
        Content types and their typed fields. Types created here apply immediately; types defined in
        config or code are shown read-only.
      </p>
    </header>

    <Toast
      v-if="toastMessage"
      :key="toastKey"
      :message="toastMessage"
      :type="toastType"
      :visible="toastVisible"
      @dismiss="toastVisible = false"
    />

    <div v-if="isLoading" class="post-types-view__loading">Loading post types...</div>

    <template v-else>
      <div v-if="runtimeDisabled" class="post-types-view__notice">
        Creating post types at runtime is not available in this edition. Types defined in config or
        code are shown read-only.
      </div>
      <div v-else class="post-types-view__toolbar">
        <Button type="button" @click="startCreate">New post type</Button>
      </div>

      <div class="post-types-view__table-wrap">
        <table class="post-types-view__table">
          <thead>
            <tr>
              <th>Name</th>
              <th>Slug</th>
              <th>Fields</th>
              <th>Content</th>
              <th>Source</th>
              <th>Actions</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="pt in store.postTypes" :key="pt.slug">
              <td>{{ pt.name }}</td>
              <td>{{ pt.slug }}</td>
              <td>{{ pt.fields?.length ?? 0 }}</td>
              <td>{{ contentCount(pt.slug) }}</td>
              <td>{{ pt.source ?? '—' }}</td>
              <td>
                <template v-if="isRuntime(pt)">
                  <Button type="button" size="small" variant="neutral" @click="startEdit(pt)"
                    >Edit</Button
                  >
                  <Button type="button" size="small" variant="danger" @click="askDelete(pt)"
                    >Delete</Button
                  >
                </template>
                <span v-else class="post-types-view__readonly">Read-only</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <form v-if="formVisible && !runtimeDisabled" class="post-types-view__form" @submit.prevent="save">
        <h2>{{ editingSlug ? 'Edit post type' : 'New post type' }}</h2>

        <FormField id="post-type-name" label="Name">
          <InputText
            id="post-type-name"
            v-model="formName"
            placeholder="Recipe"
            :disabled="isSaving"
          />
        </FormField>

        <FormField id="post-type-slug" label="Slug">
          <InputText
            id="post-type-slug"
            v-model="formSlug"
            placeholder="recipe"
            :disabled="isSaving || editingSlug !== null"
          />
        </FormField>

        <FormField id="post-type-description" label="Description">
          <InputText
            id="post-type-description"
            v-model="formDescription"
            placeholder="Cooked things"
            :disabled="isSaving"
          />
        </FormField>

        <FormField id="post-type-supports" label="Supports">
          <div class="post-types-view__supports">
            <label v-for="option in SUPPORT_OPTIONS" :key="option">
              <input v-model="formSupports" type="checkbox" :value="option" :disabled="isSaving" />
              {{ option }}
            </label>
          </div>
        </FormField>

        <SwitchToggle v-model="formHidden" label="Hidden" :disabled="isSaving" />

        <div class="post-types-view__fields">
          <h3>Fields</h3>
          <div v-for="(row, index) in fieldRows" :key="index" class="post-types-view__field-row">
            <InputText v-model="row.name" placeholder="Label" :disabled="isSaving" />
            <InputText v-model="row.slug" placeholder="key" :disabled="isSaving" />
            <Select v-model="row.type" :options="fieldTypeOptions()" :disabled="isSaving" />
            <SwitchToggle v-model="row.required" label="Required" :disabled="isSaving" />
            <textarea
              v-if="row.type === 'select' || row.type === 'multiselect'"
              v-model="row.optionsText"
              class="post-types-view__options"
              rows="2"
              placeholder="One option per line"
              :disabled="isSaving"
            />
            <Button type="button" size="small" variant="ghost" @click="removeField(index)"
              >Remove</Button
            >
          </div>
          <Button
            type="button"
            size="small"
            variant="neutral"
            :disabled="isSaving"
            @click="addField"
            >Add field</Button
          >
          <p v-if="preservedSystemFields.length" class="post-types-view__hint">
            System fields are kept as they are:
            {{ preservedSystemFields.map((f) => f.slug).join(', ') }}
          </p>
        </div>

        <div class="post-types-view__actions">
          <Button type="submit" :is-loading="isSaving">
            {{ editingSlug ? 'Save changes' : 'Create post type' }}
          </Button>
          <Button type="button" variant="neutral" :disabled="isSaving" @click="formVisible = false"
            >Cancel</Button
          >
        </div>
      </form>
    </template>

    <ConfirmationDialog
      :is-open="confirmationDialog.isOpen"
      :title="confirmationDialog.title"
      :message="confirmationDialog.message"
      :confirm-button-text="confirmationDialog.confirmButtonText"
      @confirm="handleConfirm"
      @cancel="handleCancel"
    />
  </div>
</template>

<style scoped>
.post-types-view__loading {
  padding: 2rem;
  color: var(--brand-dark-2);
}

.post-types-view__toolbar {
  margin-bottom: 1rem;
}

.post-types-view__notice {
  margin-bottom: 1rem;
  padding: 0.75rem 1rem;
  border: 1px solid var(--color-border, #e5e7eb);
  border-radius: 0.375rem;
  color: var(--brand-dark-2);
}

.post-types-view__options {
  font: inherit;
  padding: 0.5rem;
  border: 1px solid var(--color-border);
  border-radius: 0.5rem;
  background: var(--color-background);
  color: var(--color-text);
}

.post-types-view__table-wrap {
  overflow-x: auto;
  margin-bottom: 2rem;
}

.post-types-view__table {
  width: 100%;
  min-width: 470px;
  border-collapse: collapse;
}

.post-types-view__table th,
.post-types-view__table td {
  text-align: left;
  padding: 0.5rem 0.75rem;
  border-bottom: 1px solid var(--color-border, #e5e7eb);
}

.post-types-view__readonly {
  color: var(--brand-dark-2);
  font-size: 0.875rem;
}

.post-types-view__form {
  max-width: 44rem;
  display: flex;
  flex-direction: column;
  gap: 1rem;
}

.post-types-view__supports {
  display: flex;
  gap: 1rem;
  flex-wrap: wrap;
}

.post-types-view__field-row {
  display: flex;
  gap: 0.5rem;
  align-items: center;
  flex-wrap: wrap;
  margin-bottom: 0.5rem;
}

.post-types-view__hint {
  font-size: 0.875rem;
  color: var(--brand-dark-2);
}

.post-types-view__actions {
  display: flex;
  gap: 0.75rem;
}
</style>
