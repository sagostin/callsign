<template>
  <div class="system-media-page">
    <div class="view-header">
      <div class="header-content">
        <h2>Sounds</h2>
        <p class="text-muted text-sm">Manage global audio resources: sounds and music on hold.</p>
      </div>
      <div class="header-actions">
        <!-- Dynamic Actions based on active tab -->
        <template v-if="activeTab === 'sounds'">
           <button class="btn-secondary" @click="showImportModal = true">
            <DownloadIcon class="btn-icon" /> Import Pack
          </button>
          <button class="btn-primary" @click="showUploadSoundModal = true">
            <UploadIcon class="btn-icon" /> Upload Sound
          </button>
        </template>
        
        <template v-if="activeTab === 'music'">
          <button class="btn-primary" @click="showUploadMusicModal = true">
            <UploadIcon class="btn-icon" /> Upload Music
          </button>
        </template>

        <!-- Phrases actions hidden temporarily -->
        <!-- <template v-if="activeTab === 'phrases'">
          <button class="btn-primary" @click="createPhrase">
            <PlusIcon class="btn-icon" /> New Phrase
          </button>
        </template> -->
      </div>
    </div>

    <!-- Tabs -->
    <div class="tabs">
      <button class="tab" :class="{ active: activeTab === 'sounds' }" @click="activeTab = 'sounds'">
        <Volume2 class="tab-icon" /> System Sounds
      </button>
      <button class="tab" :class="{ active: activeTab === 'music' }" @click="activeTab = 'music'">
        <MusicIcon class="tab-icon" /> Music On Hold
      </button>
      <!-- Phrases tab hidden temporarily -->
      <!-- <button class="tab" :class="{ active: activeTab === 'phrases' }" @click="activeTab = 'phrases'">
        <MessageSquare class="tab-icon" /> Phrases
      </button> -->
    </div>

    <!-- CONTENT: SYSTEM SOUNDS -->
    <div v-if="activeTab === 'sounds'" class="tab-content">
       <div class="file-browser-layout">
          <!-- Sidebar: Folders/Languages -->
          <div class="browser-sidebar">
             <div class="sidebar-section">
                <div class="section-title">LANGUAGES</div>
                <div class="lang-list">
                   <!-- Root folders (typically languages) from tree -->
                   <div v-for="folder in soundRootFolders" :key="folder.path" 
                        class="lang-item" 
                        :class="{ active: currentSoundPath.startsWith(folder.name) }"
                        @click="navigateToSoundRoot(folder)">
                        <span class="flag">{{ getFlagForLang(folder.name) }}</span>
                        <span class="name">{{ formatLangName(folder.name) }}</span>
                   </div>
                </div>
             </div>
          </div>

          <!-- Main: File List -->
          <div class="browser-main">
             <div class="browser-toolbar">
                <div class="breadcrumbs">
                   <span class="crumb root" @click="resetSoundPath">Sounds</span>
                   <span class="sep" v-if="currentSoundPath">/</span>
                   <span v-for="(part, idx) in currentSoundPathParts" :key="idx" class="crumb" @click="navigateToSoundBreadcrumb(idx)">
                      {{ part }} <span class="sep" v-if="idx < currentSoundPathParts.length - 1">/</span>
                   </span>
                </div>
             </div>
             
             <div class="file-grid">
               <!-- Parent Folder -->
               <div v-if="currentSoundPath" class="file-card folder back-folder" @click="navigateUpSound">
                  <FolderIcon class="icon" />
                  <span class="name">..</span>
               </div>

               <!-- Folders -->
               <div v-for="folder in currentSoundFolders" :key="folder.name" class="file-card folder" @click="enterSoundFolder(folder)">
                  <FolderIcon class="icon" />
                  <span class="name">{{ folder.name }}</span>
               </div>
               
               <!-- Files -->
               <div v-for="file in currentSoundFiles" :key="file.name" class="file-card file" @click="togglePlaySound(file)">
                  <div class="file-icon-wrapper" :class="{ playing: isFilePlaying(file) }">
                    <PauseIcon v-if="isFilePlaying(file) && isPlaying" class="icon" />
                    <PlayIcon v-else class="icon" />
                  </div>
                  <div class="file-info">
                     <span class="name">{{ file.name }}</span>
                     <span class="size">{{ formatSize(file.size) }}</span>
                  </div>
               </div>
               
               <div v-if="!currentSoundFolders.length && !currentSoundFiles.length" class="empty-state">
                  <span class="text-muted">Empty folder</span>
               </div>
             </div>
          </div>
       </div>
    </div>

    <!-- CONTENT: MUSIC ON HOLD -->
    <div v-if="activeTab === 'music'" class="tab-content">
       <div class="file-browser-layout">
          <!-- Sidebar: Rates/Groups -->
          <div class="browser-sidebar">
             <div class="sidebar-section">
                <div class="section-title">SAMPLE RATES</div>
                <!-- Logic to list top-level music folders (8000, 16000, etc) -->
                <div class="folder-list">
                   <div v-for="folder in musicRootFolders" :key="folder.name" 
                        class="folder-item"
                        :class="{ active: currentMusicPath.startsWith(folder.name) }"
                        @click="navigateToMusicFolder(folder.name)">
                      <MusicIcon class="icon-xs" />
                      <span>{{ folder.name }}</span>
                      <span class="badge">{{ folder.childCount }}</span>
                   </div>
                </div>
             </div>
          </div>

          <!-- Main: Music Files -->
          <div class="browser-main">
             <div class="browser-toolbar">
                <div class="breadcrumbs">
                   <span class="crumb root" @click="currentMusicPath=''">Music</span>
                   <span class="sep">/</span>
                   <span v-for="(part, idx) in currentMusicPath.split('/')" :key="idx" class="crumb">
                      {{ part }} <span class="sep">/</span>
                   </span>
                </div>
             </div>

             <div class="file-grid">
                <!-- Subfolders (Playlists) -->
                <div v-for="folder in currentMusicFolders" :key="folder.name" class="file-card folder" @click="enterMusicFolder(folder)">
                   <FolderIcon class="icon" />
                   <span class="name">{{ folder.name }}</span>
                </div>

                <!-- Music Files -->
                <div v-for="file in currentMusicFiles" :key="file.name" class="file-card file">
                   <div class="file-icon-wrapper music" :class="{ playing: isFilePlaying(file) }">
                     <PauseIcon v-if="isFilePlaying(file) && isPlaying" class="icon" />
                     <MusicIcon v-else class="icon" />
                   </div>
                   <div class="file-info">
                      <span class="name">{{ file.name }}</span>
                      <span class="size">{{ formatSize(file.size) }}</span>
                   </div>
                   <div class="file-actions">
                      <button :aria-label="`${isFilePlaying(file) && isPlaying ? 'Pause' : 'Play'} ${file.name}`" class="btn-icon small" @click.stop="togglePlayMusic(file)">
                        <PauseIcon v-if="isFilePlaying(file) && isPlaying" class="icon-sm" />
                        <PlayIcon v-else class="icon-sm" />
                      </button>
                      <button :aria-label="`Delete ${file.name}`" class="btn-icon small danger" @click.stop="deleteMusic(file)"><Trash2Icon class="icon-sm" /></button>
                   </div>
                </div>
             </div>
          </div>
       </div>
    </div>

    <!-- CONTENT: PHRASES (Hidden) -->
    <!-- <div v-if="activeTab === 'phrases'" class="tab-content">
       <div class="phrases-layout">
           ...
       </div>
    </div> -->

    <!-- API Audio Player (Hidden) -->
    <audio ref="audioPlayer" @ended="onAudioEnded" @error="onAudioError"></audio>

    <!-- Modals (Placeholders for now) -->
    <div v-if="showImportModal || showUploadSoundModal || showUploadMusicModal" class="modal-overlay" @click.self="closeModals">
        <div class="modal-card">
            <div class="modal-header">
                <h3>Upload / Import</h3>
                <button aria-label="Close" class="close-btn" @click="closeModals">×</button>
            </div>
            <div class="modal-body">
                <p>Upload functionality implementation pending.</p>
            </div>
        </div>
    </div>

  </div>
</template>

<script setup>
import { askFirst } from '@/composables/useAsk'
import { ref, onMounted, computed, watch, inject } from 'vue'
import { 
  Volume2, Music as MusicIcon, MessageSquare, Download as DownloadIcon, 
  Upload as UploadIcon, Plus as PlusIcon, Folder as FolderIcon,
  FileAudio as FileAudioIcon, Play as PlayIcon, Pause as PauseIcon, Trash2 as Trash2Icon,
  Search as SearchIcon, Edit as EditIcon
} from 'lucide-vue-next'
import { systemAPI } from '../../services/api'

const toast = inject('toast', null)

const activeTab = ref('sounds')
const isLoading = ref(false)

// Data
const soundsTree = ref([]) 
const musicTree = ref([]) 
const phrases = ref([])

// State
const currentSoundPath = ref('en/us/callie') 
const currentMusicPath = ref('8000') 
const currentlyPlayingFile = ref(null) // { path: '...' }
const isPlaying = ref(false)
const audioPlayer = ref(null)

// UI State
const showImportModal = ref(false)
const showUploadSoundModal = ref(false)
const showUploadMusicModal = ref(false)
const phrasesSearchQuery = ref('')
const phrasesFilterLanguage = ref('')

const closeModals = () => {
    showImportModal.value = false
    showUploadSoundModal.value = false
    showUploadMusicModal.value = false
}

// -- SOUNDS LOGIC --
// Root folders are derived from tree
const soundRootFolders = computed(() => {
    // Check if we have data
    if (!soundsTree.value) return []
    // If array, just filter
    if (Array.isArray(soundsTree.value)) {
        return soundsTree.value.filter(n => n.type === 'directory')
    }
    // If it's single root node
    if (soundsTree.value.children) {
        return soundsTree.value.children.filter(n => n.type === 'directory')
    }
    return []
})

const getFlagForLang = (name) => {
    if (name === 'en') return '🇺🇸' // Default assumption or check children
    if (name === 'fr') return '🇫🇷'
    if (name === 'es') return '🇪🇸'
    if (name === 'ru') return '🇷🇺'
    if (name === 'it') return '🇮🇹'
    if (name === 'pt') return '🇵🇹'
    return '📁'
}

const formatLangName = (name) => {
    const map = {
        'en': 'English', 'fr': 'French', 'es': 'Spanish', 'ru': 'Russian', 
        'it': 'Italian', 'pt': 'Portuguese'
    }
    return map[name] || name
}

const navigateToSoundRoot = (folder) => { 
    currentSoundPath.value = folder.name
    // Try to auto-navigate to common subfolders if they exist (e.g. us/callie)
    // Actually, user wants full file viewer, so respecting hierarchy is better.
    // But preserving 'en/us/callie' default behavior might be good if it exists.
    if (folder.name === 'en') {
         // Check if 'us' exists
         const us = folder.children?.find(c => c.name === 'us')
         if (us) {
             currentSoundPath.value = 'en/us'
             const callie = us.children?.find(c => c.name === 'callie')
             if (callie) {
                 currentSoundPath.value = 'en/us/callie'
             }
         }
    }
}

const resetSoundPath = () => { currentSoundPath.value = '' }

const currentSoundPathParts = computed(() => {
    return currentSoundPath.value ? currentSoundPath.value.split('/') : []
})

const navigateToSoundBreadcrumb = (index) => {
    const parts = currentSoundPathParts.value
    currentSoundPath.value = parts.slice(0, index + 1).join('/')
}

const navigateUpSound = () => {
    if (!currentSoundPath.value) return
    const parts = currentSoundPath.value.split('/')
    parts.pop()
    currentSoundPath.value = parts.join('/')
}

const getNodeByPath = (tree, path) => {
    if (!tree) return null
    
    // Standardise: tree is array of nodes.
    let currentChildren = Array.isArray(tree) ? tree : (tree.children || [])
    
    if (!path) return { children: currentChildren }

    const parts = path.split('/').filter(Boolean)
    let currentNode = { children: currentChildren }
    
    for (const part of parts) {
        if (!currentNode) return null
        if (!currentNode.children) return null
        
        currentNode = currentNode.children.find(n => n.name === part)
    }
    return currentNode
}

const currentSoundNode = computed(() => {
    return getNodeByPath(soundsTree.value, currentSoundPath.value)
})

const currentSoundFolders = computed(() => {
    const node = currentSoundNode.value
    if (!node || !node.children) return []
    return node.children.filter(c => c.type === 'directory')
})

const currentSoundFiles = computed(() => {
    const node = currentSoundNode.value
    if (!node || !node.children) return []
    return node.children.filter(c => c.type === 'file')
})

const enterSoundFolder = (folder) => {
    if (currentSoundPath.value) {
        currentSoundPath.value = currentSoundPath.value + '/' + folder.name
    } else {
        currentSoundPath.value = folder.name
    }
}

// -- MUSIC LOGIC --
const musicRootFolders = computed(() => {
    return musicTree.value
        .filter(n => n.type === 'directory')
        .map(n => ({ name: n.name, childCount: countMusicFiles(n) }))
})

const countMusicFiles = (node) => {
    if (!node.children) return 0
    let count = 0
    for (const child of node.children) {
        if (child.type === 'file') count++
        else count += countMusicFiles(child)
    }
    return count
}

const navigateToMusicFolder = (path) => { currentMusicPath.value = path }

const currentMusicNode = computed(() => {
    return getNodeByPath(musicTree.value, currentMusicPath.value)
})

const currentMusicFolders = computed(() => {
    const node = currentMusicNode.value
    if (!node || !node.children) return []
    return node.children.filter(c => c.type === 'directory')
})

const currentMusicFiles = computed(() => {
    const node = currentMusicNode.value
    if (!node || !node.children) return []
    return node.children.filter(c => c.type === 'file')
})

const enterMusicFolder = (folder) => {
    currentMusicPath.value = currentMusicPath.value ? (currentMusicPath.value + '/' + folder.name) : folder.name
}


// -- PLAYBACK STATE --

const isFilePlaying = (file) => {
    return currentlyPlayingFile.value?.path === file.path
}

const togglePlaySound = (file) => {
    if (isFilePlaying(file)) {
        // Toggle pause/play
        if (isPlaying.value) {
            audioPlayer.value.pause()
            isPlaying.value = false
        } else {
            audioPlayer.value.play()
            isPlaying.value = true
        }
    } else {
        playFile('sounds', file)
    }
}

const togglePlayMusic = (file) => {
    if (isFilePlaying(file)) {
        if (isPlaying.value) {
            audioPlayer.value.pause()
            isPlaying.value = false
        } else {
            audioPlayer.value.play()
            isPlaying.value = true
        }
    } else {
        playFile('music', file)
    }
}

const playFile = async (type, file) => {
    // Stop current if any
    if (audioPlayer.value) {
        audioPlayer.value.pause()
    }
    
    currentlyPlayingFile.value = file
    isPlaying.value = false // Loading...

    try {
        const token = localStorage.getItem('token')
        const endpoint = type === 'music' ? '/api/system/media/music/stream' : '/api/system/media/sounds/stream'
        
        // Use fetch to get blob to pass auth header, unless we can pass token in url
        const response = await fetch(`${endpoint}?path=${encodeURIComponent(file.path)}`, {
            headers: { 'Authorization': `Bearer ${token}` }
        })
        
        if (!response.ok) throw new Error(`Failed: ${response.status}`)
        
        const blob = await response.blob()
        const blobUrl = URL.createObjectURL(blob)
        
        if (audioPlayer.value) {
            audioPlayer.value.src = blobUrl
            audioPlayer.value.play()
            isPlaying.value = true
        }
        
    } catch (e) {
        console.error('Failed to play', e)
        currentlyPlayingFile.value = null
        isPlaying.value = false
        toast?.error(e.message, "The file couldn't be played")
    }
}

const onAudioEnded = () => {
    isPlaying.value = false
    // we keep currentlyPlayingFile set so user knows what was playing, 
    // or we can clear it. Let's keep it but show as paused (or just stopped).
    // Usually nice to reset to Play icon.
    // If we want it to look "stopped", we can clear it.
    currentlyPlayingFile.value = null 
}

const onAudioError = (e) => {
    console.error("Audio error", e)
    isPlaying.value = false
    currentlyPlayingFile.value = null
}

const deleteMusic = async (file) => {
    if (!(await askFirst(`Delete ${file.name}?`, 'Delete'))) return
    try {
        await systemAPI.deleteMusic({ path: file.path })
        loadData()
    } catch (e) {
        console.error('Failed to delete music', e)
        toast?.error(e.message, "The file couldn't be deleted")
    }
}

const formatSize = (bytes) => {
    if(bytes === 0) return '0 B'
    const k = 1024
    const sizes = ['B', 'KB', 'MB', 'GB']
    const i = Math.floor(Math.log(bytes) / Math.log(k))
    return parseFloat((bytes / Math.pow(k, i)).toFixed(1)) + ' ' + sizes[i]
}

// API
const loadData = async () => {
    isLoading.value = true
    try {
        const [soundsRes, musicRes] = await Promise.all([
            systemAPI.listSounds(),
            systemAPI.listMusic()
        ])
        soundsTree.value = soundsRes.data || []
        musicTree.value = musicRes.data || []
        
        // phrases.value = ...
    } catch(e) {
        console.error("Failed to load media", e)
    } finally {
        isLoading.value = false
    }
}

onMounted(() => {
    loadData()
})

</script>

<style scoped>
.system-media-page { height: 100%; display: flex; flex-direction: column; }
.view-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: 20px; flex-shrink: 0; }
.header-content h2 { margin: 0 0 4px; }
.header-actions { display: flex; gap: 8px; }

/* Tabs */
.tabs { display: flex; gap: 2px; border-bottom: 1px solid var(--border-color); margin-bottom: 0; flex-shrink: 0; }
.tab { display: flex; align-items: center; gap: 8px; padding: 12px 20px; background: transparent; border: 1px solid transparent; border-bottom: none; cursor: pointer; font-size: 13px; font-weight: 500; color: var(--text-muted); border-radius: 6px 6px 0 0; transition: all 0.2s; }
.tab:hover { background: var(--bg-hover); }
.tab.active { background: white; border-color: var(--border-color); color: var(--primary-color); margin-bottom: -1px; font-weight: 600; }
.tab-icon { width: 16px; height: 16px; }

/* Tab Content */
.tab-content { flex: 1; background: white; border: 1px solid var(--border-color); border-top: none; display: flex; overflow: hidden; }

/* File Browser Layout */
.file-browser-layout { display: flex; width: 100%; height: 100%; }
.browser-sidebar { width: 240px; border-right: 1px solid var(--border-color); background: var(--bg-app); overflow-y: auto; padding: 20px 0; }
.browser-main { flex: 1; display: flex; flex-direction: column; overflow: hidden; background: white; }

.sidebar-section { margin-bottom: 24px; }
.section-title { padding: 0 20px; font-size: 11px; font-weight: 700; color: var(--text-muted); margin-bottom: 8px; }

.lang-item, .folder-item { display: flex; align-items: center; gap: 10px; padding: 8px 20px; cursor: pointer; font-size: 13px; color: var(--text-primary); }
.lang-item:hover, .folder-item:hover { background: rgba(0,0,0,0.03); }
.lang-item.active, .folder-item.active { background: var(--primary-light); color: var(--primary-color); font-weight: 500; }
.lang-item .flag { font-size: 16px; }
.folder-item .badge { margin-left: auto; font-size: 10px; background: rgba(0,0,0,0.1); padding: 2px 6px; border-radius: 10px; }

/* Browser Toolbar */
.browser-toolbar { padding: 16px 24px; border-bottom: 1px solid var(--border-color); display: flex; align-items: center; }
.breadcrumbs { display: flex; align-items: center; font-size: 13px; color: var(--text-muted); }
.crumb { display: flex; align-items: center; cursor: pointer; }
.crumb:hover { text-decoration: underline; }
.crumb.root { font-weight: 600; color: var(--primary-color); }
.sep { margin: 0 8px; color: var(--text-muted-light); }

/* File Grid */
.file-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(140px, 1fr)); gap: 16px; padding: 24px; overflow-y: auto; align-content: start; }
.file-card { border: 1px solid var(--border-color); border-radius: 8px; padding: 16px; display: flex; flex-direction: column; align-items: center; text-align: center; gap: 10px; transition: all 0.2s; cursor: pointer; position: relative; user-select: none; }
.file-card:hover { border-color: var(--primary-color); box-shadow: 0 4px 12px rgba(0,0,0,0.05); }
.file-card.back-folder { background: #f8fafc; border-style: dashed; }

.file-card .icon { width: 32px; height: 32px; color: var(--text-muted); transition: color 0.2s; }
.file-card.folder .icon { color: #fbbf24; }
.file-card .file-icon-wrapper.playing .icon { color: var(--primary-color); }

.file-card .file-icon-wrapper.music { position: relative; }
.file-card .file-icon-wrapper.music .icon { color: #8b5cf6; }
.file-card .file-icon-wrapper.music.playing .icon { color: var(--primary-color); }

.file-card .name { font-size: 13px; font-weight: 500; word-break: break-word; line-height: 1.3; }
.file-card .size { font-size: 11px; color: var(--text-muted); }

.file-card .file-actions { position: absolute; top: 8px; right: 8px; display: none; gap: 4px; }
.file-card:hover .file-actions { display: flex; }

.empty-state { grid-column: 1 / -1; text-align: center; padding: 40px; color: var(--text-muted); font-size: 14px; }

/* Modal */
.modal-overlay { position: fixed; inset: 0; background: rgba(0,0,0,0.5); z-index: 100; display: flex; align-items: center; justify-content: center; }
.modal-card { background: white; border-radius: 12px; width: 90%; max-width: 480px; }
.modal-header { display: flex; justify-content: space-between; align-items: center; padding: 16px 20px; border-bottom: 1px solid var(--border-color); }
.modal-header h3 { margin: 0; font-size: 16px; }
.close-btn { width: 28px; height: 28px; border: none; background: #f1f5f9; border-radius: 6px; font-size: 18px; cursor: pointer; }
.modal-body { padding: 20px; }

/* Buttons */
.btn-primary, .btn-secondary { display: flex; align-items: center; gap: 6px; padding: 8px 16px; border-radius: 6px; font-size: 13px; font-weight: 500; cursor: pointer; border: none; }
.btn-primary { background: var(--primary-color); color: white; }
.btn-secondary { background: white; border: 1px solid var(--border-color); }
.btn-icon { width: 14px; height: 14px; }
.btn-icon.small { width: 24px; height: 24px; padding: 0; justify-content: center; background: white; border: 1px solid var(--border-color); border-radius: 4px; }
.btn-icon.small:hover { border-color: var(--primary-color); color: var(--primary-color); }
.btn-icon.danger:hover { border-color: #ef4444; color: #ef4444; }
</style>
