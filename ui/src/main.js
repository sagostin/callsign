import { createApp } from 'vue'
import './styles/index.css'
import './styles/layout.css'
import './styles/forms.css'
import App from './App.vue'
import router from './router'
import './services/appInstall' // the browser may offer to install at once

createApp(App).use(router).mount('#app')
