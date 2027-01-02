import { createApp } from 'vue'
import './styles/index.css'
import './styles/components.css'
import './styles/layout.css'
import './styles/forms.css'
import './styles/auth.css'
import App from './App.vue'
import router from './router'
import stack from './directives/stack'
import './services/appInstall' // the browser may offer to install at once

const app = createApp(App)
// Without this, an error as one page opens stops every page after it from
// opening, until the browser is reloaded.
app.config.errorHandler = (err, _component, where) => console.error(`Error in ${where}:`, err)
app.directive('stack', stack)
app.use(router).mount('#app')
