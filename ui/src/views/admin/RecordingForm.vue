<template>
  <div class="form-container">
    <div class="form-header">
      <h2>Upload Recording</h2>
      <button class="btn-secondary" @click="$router.back()">Cancel</button>
    </div>

    <div class="form-card">
       <div class="form-group">
        <label>Recording Name</label>
        <input v-model="form.name" type="text" class="input-field" placeholder="e.g. Holiday greeting">
      </div>
      
      <div class="form-group">
        <label for="rf-type">Type</label>
        <select id="rf-type" v-model="form.type" class="input-field">
          <option value="custom">Custom</option>
          <option value="greeting">Greeting</option>
          <option value="recording">Recording</option>
          <option value="music">Music</option>
          <option value="queue">Queue</option>
        </select>
      </div>

       <div class="form-group">
        <label>Description</label>
        <textarea v-model="form.description" class="input-field" rows="2"></textarea>
      </div>

       <div class="form-group">
        <label>Audio File</label>
        <div class="upload-zone">
           <div class="upload-icon">⬆️</div>
           <div class="upload-text">
              <strong v-if="form.file">{{ form.file.name }}</strong>
              <template v-else><strong>Click to upload</strong> or drag and drop</template><br>
              <span class="sub-text">WAV, MP3, or OGG</span>
           </div>
           <input type="file" class="file-input" accept=".wav,.mp3,.ogg" @change="onFileSelect">
        </div>
      </div>

      <div class="form-actions">
        <button class="btn-primary" @click="save" :disabled="isUploading">{{ isUploading ? 'Uploading...' : 'Upload File' }}</button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, inject } from 'vue'
import { useRouter } from 'vue-router'
import { audioLibraryAPI } from '../../services/api'

const toast = inject('toast')
const router = useRouter()
const isUploading = ref(false)

const form = ref({
  name: '',
  description: '',
  type: 'custom',
  file: null
})

const onFileSelect = (e) => {
  form.value.file = e.target?.files?.[0] || null
  if (form.value.file && !form.value.name) {
    form.value.name = form.value.file.name.replace(/\.[^.]+$/, '')
  }
}

const save = async () => {
  if (!form.value.file) {
    toast?.error('Please select a file to upload')
    return
  }
  if (!form.value.name.trim()) {
    toast?.error('Give the recording a name')
    return
  }
  isUploading.value = true
  try {
    const formData = new FormData()
    formData.append('file', form.value.file)
    formData.append('name', form.value.name)
    formData.append('type', form.value.type)
    if (form.value.description) formData.append('description', form.value.description)
    await audioLibraryAPI.upload(formData)
    toast?.success('Recording uploaded')
    router.push('/admin/audio-library')
  } catch (err) {
    toast?.error(err?.message || 'Upload failed', 'Failed to upload recording')
  } finally {
    isUploading.value = false
  }
}
</script>

<style scoped>
.form-container { max-width: 500px; margin: 0 auto; }
.form-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: 24px; }
.form-card { background: white; padding: 24px; border-radius: var(--radius-md); border: 1px solid var(--border-color); }
.form-group { margin-bottom: 16px; display: flex; flex-direction: column; gap: 6px; }

label { font-size: 11px; font-weight: 700; text-transform: uppercase; color: var(--text-muted); }
.input-field { padding: 10px; border: 1px solid var(--border-color); border-radius: var(--radius-sm); font-size: 14px; outline: none; }
.input-field:focus { border-color: var(--primary-color); }

.upload-zone {
  border: 2px dashed var(--border-color);
  border-radius: var(--radius-md);
  padding: 40px;
  text-align: center;
  background: var(--bg-app);
  cursor: pointer;
  position: relative;
  transition: border-color 0.2s;
  overflow: hidden;
}
.upload-zone:hover { border-color: var(--primary-color); }

.upload-text { font-size: 13px; color: var(--text-muted); line-height: 1.5; margin-top: 12px; }
.upload-icon { font-size: 24px; }
.file-input { position: absolute; top: 0; left: 0; width: 100%; height: 100%; opacity: 0; cursor: pointer; }

.btn-primary:disabled { opacity: 0.6; cursor: not-allowed; }
.btn-primary { background: var(--primary-color); color: white; border: none; padding: 10px 24px; border-radius: var(--radius-sm); font-weight: 600; cursor: pointer; }
.btn-secondary { background: white; border: 1px solid var(--border-color); color: var(--text-main); padding: 8px 16px; border-radius: var(--radius-sm); font-weight: 500; cursor: pointer; }
.form-actions { margin-top: 24px; display: flex; justify-content: flex-end; }
</style>
