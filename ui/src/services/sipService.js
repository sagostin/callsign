/**
 * SIP.js Service for WebRTC calling
 * Integrates SIP.js with the Callsign dialer through the website's /sip.
 *
 * Architecture:
 *   Browser (SIP.js) → wss://<site>/sip → proxy → FreeSWITCH mod_sofia → PBX dialplan
 *
 * The browser provisions itself as a web_client endpoint via /api/registrations/provision,
 * receives SIP credentials, then connects directly to FreeSWITCH over WebSocket.
 */

import { ref, reactive, computed } from 'vue'
import { UserAgent, Registerer, Inviter, SessionState, RegistererState, Web } from 'sip.js'
import api, { extensionPortalAPI } from './api'

// Through the website, the proxy takes the encryption off and FreeSWITCH gets
// a plain WebSocket. It leaves messages that say WSS there unanswered.
class ThroughWebsite extends Web.Transport {
  get protocol() { return 'WS' }
}

// SIP Connection States
export const SipState = {
  DISCONNECTED: 'disconnected',
  CONNECTING: 'connecting',
  CONNECTED: 'connected',
  REGISTERED: 'registered',
  FAILED: 'failed'
}

// Call States
export const CallState = {
  IDLE: 'idle',
  DIALING: 'dialing',
  RINGING: 'ringing',
  EARLY_MEDIA: 'early_media',
  ESTABLISHED: 'established',
  HOLDING: 'holding',
  HELD: 'held',
  TERMINATED: 'terminated'
}

// Audio Mode - determines which device handles audio
export const AudioMode = {
  SOFTPHONE: 'softphone',       // Browser WebRTC
  DESK_PHONE: 'desk_phone',     // Bound to physical desk phone
  MOBILE: 'mobile',              // Mobile device
  CALL_ME: 'call_me'             // Click-to-call - system calls you
}

// Create a reactive SIP service instance
export function useSipService() {
  // Connection state
  const state = reactive({
    connectionState: SipState.DISCONNECTED,
    callState: CallState.IDLE,
    audioMode: AudioMode.SOFTPHONE,
    boundDevice: null,
    registeredDevices: [],
    error: null,
    // Why the last call failed or ended early, for the dialer to show;
    // it clears it once shown.
    callError: null,
    // The last call that stopped ringing here unanswered: { name, number }.
    missed: null,
    // The softphone is turned off here: connecting again won't help.
    refused: false
  })

  // Current call info
  const currentCall = reactive({
    id: null,
    remoteNumber: '',
    remoteName: '',
    direction: null, // 'inbound' | 'outbound'
    startTime: null,
    duration: 0,
    muted: false,
    onHold: false,
    answering: false, // Answer pressed, not connected yet
    wake: '' // the push that woke the app for this call
  })

  // The second call of an attended transfer: the person consulted while the
  // current call is on hold.
  const consult = reactive({
    state: null, // null | 'calling' | 'connecting' | 'talking' | 'joining'
    number: ''
  })

  // Configuration (populated from server + provisioning)
  const config = reactive({
    server: '',      // e.g., 'wss://sip.callsign.io:7443'
    throughWebsite: false, // server is this site's /sip
    domain: '',      // e.g., 'sip.callsign.io'
    extension: '',
    password: '',
    displayName: '',
    authToken: '',   // JWT for API calls
    userId: null,    // User ID for provisioning
    extensionId: null, // Extension ID for provisioning
    stunServers: ['stun:stun.l.google.com:19302'],
    turnServers: []
  })

  // SIP.js objects (not reactive — these are complex objects)
  let remoteAudio = null
  let userAgent = null
  let registerer = null
  let session = null
  let consultSession = null
  let durationInterval = null
  let attempts = 0

  // ============================================
  // INITIALIZATION
  // ============================================

  /**
   * Initialize the SIP service with user credentials
   */
  async function initialize(options) {
    console.log('[SIP] Initializing SIP service...', { extension: options.extension, displayName: options.displayName })

    config.server = options.server || config.server
    config.domain = options.domain || config.domain
    config.extension = options.extension || config.extension
    config.password = options.password || config.password
    config.displayName = options.displayName || config.displayName
    config.authToken = options.authToken || config.authToken
    config.userId = options.userId || config.userId
    config.extensionId = options.extensionId || config.extensionId
    if (options.stunServers) config.stunServers = options.stunServers
    if (options.turnServers) config.turnServers = options.turnServers

    // Create audio elements for media
    if (state.audioMode === AudioMode.SOFTPHONE) {
      setupAudioElements()
    }

    // Fetch available devices for binding
    await fetchRegisteredDevices()

    return true
  }

  /**
   * Fetch WebRTC configuration from the backend
   */
  async function fetchWebRTCConfig() {
    try {
      const res = await extensionPortalAPI.getWebRTCConfig()
      const data = res.data || res.data?.data || {}

      // A path is on this site.
      config.throughWebsite = !!data.wss_url?.startsWith('/')
      if (data.wss_url) config.server = new URL(data.wss_url, location.origin.replace(/^http/, 'ws')).href
      // Keep the domain from sign-in: it's the extension's tenant's.
      if (data.sip_domain && !config.domain) config.domain = data.sip_domain
      if (data.stun_servers?.length) config.stunServers = data.stun_servers
      if (data.turn_servers?.length) config.turnServers = data.turn_servers

      console.log('[SIP] WebRTC config loaded:', { server: config.server, domain: config.domain })
      return data.enabled !== false
    } catch (error) {
      console.warn('[SIP] Failed to fetch WebRTC config:', error)
      return false
    }
  }

  /**
   * Create audio elements for WebRTC media
   */
  function setupAudioElements() {
    if (!remoteAudio) {
      remoteAudio = new Audio()
      remoteAudio.autoplay = true
    }
  }

  /**
   * Fetch devices/endpoints registered to this extension from the API
   */
  async function fetchRegisteredDevices() {
    try {
      const extensionId = config.extensionId
      if (!extensionId) {
        state.registeredDevices = [
          { id: 'softphone', type: 'softphone', name: 'Browser Softphone', status: 'available', mac: null }
        ]
        return
      }

      const response = await fetch(`/api/registrations/extension/${extensionId}`, {
        headers: {
          'Authorization': `Bearer ${config.authToken}`,
          'Content-Type': 'application/json'
        }
      })

      if (response.ok) {
        const data = await response.json()
        const devices = [
          { id: 'softphone', type: 'softphone', name: 'Browser Softphone', status: 'available', mac: null }
        ]
        if (data.registrations) {
          for (const reg of data.registrations) {
            devices.push({
              id: reg.uuid,
              type: reg.endpoint_type === 'device' ? 'desk_phone' : reg.endpoint_type,
              name: reg.device_label || reg.registration_user,
              status: reg.status,
              mac: reg.device?.mac || null,
              registrationUser: reg.registration_user,
              endpointType: reg.endpoint_type
            })
          }
        }
        state.registeredDevices = devices
      } else {
        console.warn('[SIP] Failed to fetch registered devices, using defaults')
        state.registeredDevices = [
          { id: 'softphone', type: 'softphone', name: 'Browser Softphone', status: 'available', mac: null }
        ]
      }
    } catch (error) {
      console.warn('[SIP] Error fetching devices:', error)
      state.registeredDevices = [
        { id: 'softphone', type: 'softphone', name: 'Browser Softphone', status: 'available', mac: null }
      ]
    }
  }

  /**
   * Get or create a persistent instance ID for this browser
   */
  function getInstanceId() {
    let instanceId = localStorage.getItem('callsign_sip_instance_id')
    if (!instanceId) {
      instanceId = crypto.randomUUID ? crypto.randomUUID().substring(0, 8) : Math.random().toString(36).substring(2, 10)
      localStorage.setItem('callsign_sip_instance_id', instanceId)
    }
    return instanceId
  }

  /**
   * Provision this browser as a WebRTC client endpoint
   * Returns SIP credentials for independent registration with FreeSWITCH
   */
  async function provisionWebClient() {
    const instanceId = getInstanceId()

    try {
      const response = await fetch('/api/registrations/provision', {
        method: 'POST',
        headers: {
          'Authorization': `Bearer ${config.authToken}`,
          'Content-Type': 'application/json'
        },
        body: JSON.stringify({
          endpoint_type: 'web_client',
          instance_id: instanceId,
          device_label: `Browser (${navigator.platform || 'Web'})`,
          os_info: navigator.userAgent.substring(0, 100),
          user_id: config.userId || undefined,
          extension_id: config.extensionId || undefined
        })
      })

      if (response.ok) {
        const data = await response.json()
        console.log('[SIP] Web client provisioned:', data.sip_user)
        return {
          sipUser: data.sip_user,
          sipPassword: data.sip_password,
          alreadyProvisioned: data.already_provisioned || false
        }
      } else {
        const err = await response.json()
        console.error('[SIP] Provision failed:', err.error)
        // Softphone turned off for this extension or tenant: say so.
        if (err.code === 'softphone_disabled' || err.code === 'module_disabled') {
          state.error = err.error
          state.refused = true
        }
        return null
      }
    } catch (error) {
      console.error('[SIP] Provision error:', error)
      return null
    }
  }

  // ============================================
  // CALL FAILURE MESSAGES
  // ============================================

  // callRefused is what to tell someone whose call the far end refused.
  function callRefused(code) {
    switch (code) {
      case 404: case 484: case 604: return "That number doesn't exist."
      case 480: return "Nobody's available on that number right now."
      case 486: case 600: return 'The line is busy.'
      case 487: return null // they hung up themselves
      case 403: return "The call was refused. Your extension may not be allowed to call that number."
      case 488: case 606: return "The call couldn't connect: no audio path could be agreed. Your network may be blocking it."
      case 503: return 'The phone system is busy. Try again in a moment.'
      default: return code >= 400 ? `The call couldn't be connected (${code}).` : null
    }
  }

  // mediaError explains a microphone the browser couldn't open.
  function mediaError(error) {
    switch (error?.name) {
      case 'NotAllowedError': case 'SecurityError':
        return 'Allow microphone access in your browser to make and answer calls.'
      case 'NotFoundError': case 'OverconstrainedError':
        return 'No microphone found. Plug one in and try again.'
      case 'NotReadableError':
        return 'Your microphone is in use by another app.'
      default:
        return error?.message || "The call couldn't be started."
    }
  }

  // watchMedia ends a call whose audio can't get through (the media
  // connection failed), rather than showing it as connected in silence.
  function watchMedia(currentSession) {
    const pc = currentSession.sessionDescriptionHandler?.peerConnection
    if (!pc) return
    pc.addEventListener('connectionstatechange', () => {
      if (pc.connectionState !== 'failed' || session !== currentSession) return
      console.warn('[SIP] Media connection failed; ending the call')
      state.callError = "The call connected but no audio could get through, so it was ended. Your network may be blocking it."
      if (consultSession) endSession(currentSession) // the consulted call may be fine
      else hangup()
    })
  }

  // ============================================
  // CONNECTION MANAGEMENT
  // ============================================

  // retire stops an old user agent before a new one replaces it, so its
  // registerer's events can't change the state any more.
  function retire() {
    const oldUA = userAgent
    userAgent = null
    registerer = null
    if (oldUA) {
      oldUA.stop().catch(() => {})
    }
  }

  // drop lets go of a connection that no longer works.
  function drop() {
    attempts++
    retire()
    state.connectionState = SipState.DISCONNECTED
  }

  /**
   * Connect to SIP server and register
   */
  async function connect() {
    if (state.connectionState === SipState.CONNECTED || state.connectionState === SipState.REGISTERED) {
      console.log('[SIP] Already connected')
      return true
    }
    if (state.connectionState === SipState.CONNECTING) return false

    state.connectionState = SipState.CONNECTING
    state.error = null
    // disconnect() while this is on its way calls it off.
    const attempt = ++attempts

    try {
      // Fetch WebRTC config from backend if not already set
      if (!config.server || !config.domain) {
        const enabled = await fetchWebRTCConfig()
        if (!enabled || !config.server || !config.domain) {
          console.warn('[SIP] WebRTC not configured on server')
          state.connectionState = SipState.FAILED
          state.error = "The phone system didn't say where to connect. Ask your administrator."
          return false
        }
      }

      console.log('[SIP] Connecting to', config.server)

      // Provision as independent web client if in softphone mode
      let sipUser = config.extension
      let sipPassword = config.password

      if (state.audioMode === AudioMode.SOFTPHONE && config.authToken && !(sipUser && sipPassword)) {
        const provisioned = await provisionWebClient()
        if (provisioned) {
          sipUser = provisioned.sipUser
          sipPassword = provisioned.sipPassword
          console.log('[SIP] Using provisioned web client identity:', sipUser)
        }
      }

      if (!sipUser || !sipPassword) {
        state.connectionState = SipState.FAILED
        state.error = state.error || 'No SIP credentials available'
        return false
      }

      if (attempt !== attempts) return false

      // Build ICE server configuration
      const iceServers = []
      if (config.stunServers?.length) {
        iceServers.push({ urls: config.stunServers })
      }
      if (config.turnServers?.length) {
        for (const turn of config.turnServers) {
          if (typeof turn === 'string') {
            iceServers.push({ urls: turn })
          } else if (turn.urls) {
            iceServers.push(turn)
          }
        }
      }

      // A reconnect replaces the user agent: stop the old one first.
      retire()

      // Create SIP.js UserAgent
      const uri = UserAgent.makeURI(`sip:${sipUser}@${config.domain}`)
      if (!uri) {
        throw new Error(`Failed to create SIP URI for ${sipUser}@${config.domain}`)
      }

      userAgent = new UserAgent({
        uri: uri,
        authorizationUsername: sipUser,
        authorizationPassword: sipPassword,
        ...(config.throughWebsite && { transportConstructor: ThroughWebsite }),
        transportOptions: {
          server: config.server
        },
        sessionDescriptionHandlerFactoryOptions: {
          // A network that never answers (a VPN, often) would hold up every
          // call for 5 s.
          iceGatheringTimeout: 2000,
          peerConnectionConfiguration: {
            iceServers: iceServers.length > 0 ? iceServers : undefined
          }
        },
        displayName: config.displayName || sipUser,
        logLevel: 'warn'
      })

      // Handle incoming calls
      userAgent.delegate = {
        onInvite: handleIncomingCall
      }

      // Listen for transport state changes
      const ua = userAgent
      userAgent.transport.onConnect = () => {
        if (ua !== userAgent) return
        console.log('[SIP] Transport connected')
        state.connectionState = SipState.CONNECTED
      }

      userAgent.transport.onDisconnect = (error) => {
        if (ua !== userAgent) return // a retired user agent
        console.log('[SIP] Transport disconnected', error)
        if (state.connectionState !== SipState.CONNECTING) {
          state.connectionState = SipState.DISCONNECTED
        }
        // phone.js connects again.
      }

      // Start the UserAgent (establishes WebSocket connection)
      await ua.start()
      if (attempt !== attempts) return false

      // Register with FreeSWITCH
      const reg = new Registerer(userAgent, {
        expires: 300,
        extraHeaders: []
      })
      registerer = reg

      reg.stateChange.addListener((registererState) => {
        if (reg !== registerer) return // a retired registerer
        console.log('[SIP] Registerer state:', registererState)
        switch (registererState) {
          case RegistererState.Registered:
            state.connectionState = SipState.REGISTERED
            state.error = null
            break
          case RegistererState.Unregistered:
            if (state.connectionState === SipState.REGISTERED) {
              state.connectionState = SipState.CONNECTED
            }
            break
          case RegistererState.Terminated:
            state.connectionState = SipState.DISCONNECTED
            break
        }
      })

      // Refused: its sign-in was ended, or its credentials changed. If the
      // person's own sign-in has ended too, this request sends them to sign in.
      await reg.register({ requestDelegate: { onReject: (response) => {
        if (reg !== registerer || ![401, 403].includes(response.message.statusCode)) return
        retire()
        state.error = 'The phone system refused this sign-in. Sign out of the portal and in again.'
        state.connectionState = SipState.FAILED
        api.get('/auth/me').catch(() => {})
      } } })

      console.log('[SIP] Connected and registered')
      return true

    } catch (error) {
      if (attempt !== attempts) return false
      console.error('[SIP] Connection failed:', error)
      state.connectionState = SipState.FAILED
      state.error = error.message || 'Connection failed'
      return false
    }
  }

  /**
   * Disconnect from SIP server
   */
  async function disconnect() {
    attempts++
    try {
      if (session) {
        await hangup()
      }

      if (registerer) {
        try {
          await registerer.unregister()
        } catch (e) {
          console.warn('[SIP] Unregister error (may be expected):', e.message)
        }
        registerer = null
      }

      if (userAgent) {
        try {
          await userAgent.stop()
        } catch (e) {
          console.warn('[SIP] UserAgent stop error:', e.message)
        }
        userAgent = null
      }
    } catch (e) {
      console.warn('[SIP] Disconnect error:', e.message)
    }

    state.connectionState = SipState.DISCONNECTED
    console.log('[SIP] Disconnected')
  }

  // ============================================
  // DEVICE BINDING
  // ============================================

  /**
   * Bind to a specific device for audio
   */
  function bindToDevice(device) {
    console.log('[SIP] Binding to device:', device)

    state.boundDevice = device
    state.audioMode = device.type === 'softphone' ? AudioMode.SOFTPHONE :
      device.type === 'desk_phone' ? AudioMode.DESK_PHONE :
        device.type === 'mobile' ? AudioMode.MOBILE : AudioMode.SOFTPHONE

    if (device.type !== 'softphone') {
      console.log('[SIP] Audio will be routed to:', device.name)
    }

    return true
  }

  /**
   * Unbind from device (return to softphone)
   */
  function unbindDevice() {
    const softphone = state.registeredDevices.find(d => d.type === 'softphone')
    if (softphone) {
      bindToDevice(softphone)
    }
  }

  // ============================================
  // MEDIA STREAM HANDLING
  // ============================================

  /**
   * Extract and attach remote media stream from a session to the audio element
   */
  function attachRemoteMedia(currentSession) {
    if (!currentSession || !remoteAudio) return

    const sdh = currentSession.sessionDescriptionHandler
    if (!sdh || !sdh.peerConnection) {
      console.warn('[SIP] No session description handler or peer connection')
      return
    }

    const pc = sdh.peerConnection
    const receivers = pc.getReceivers()

    if (receivers.length > 0) {
      const remoteStream = new MediaStream()
      receivers.forEach(receiver => {
        if (receiver.track) {
          remoteStream.addTrack(receiver.track)
        }
      })
      remoteAudio.srcObject = remoteStream
      remoteAudio.play().catch(e => console.warn('[SIP] Audio play error:', e.message))
      console.log('[SIP] Remote media attached')
    }

    // Also listen for new tracks (in case they arrive late)
    pc.ontrack = (event) => {
      console.log('[SIP] New track received:', event.track.kind)
      if (remoteAudio.srcObject instanceof MediaStream) {
        remoteAudio.srcObject.addTrack(event.track)
      } else {
        const stream = new MediaStream([event.track])
        remoteAudio.srcObject = stream
        remoteAudio.play().catch(e => console.warn('[SIP] Audio play error:', e.message))
      }
    }
  }

  /**
   * Detach remote media from audio element
   */
  function detachRemoteMedia() {
    if (remoteAudio) {
      remoteAudio.srcObject = null
    }
  }

  // ============================================
  // CALL MANAGEMENT
  // ============================================

  /**
   * Setup session state change listener for a call session
   */
  function setupSessionStateListener(currentSession) {
    currentSession.stateChange.addListener((newState) => {
      console.log('[SIP] Session state:', newState)

      switch (newState) {
        case SessionState.Establishing:
          state.callState = CallState.RINGING
          break

        case SessionState.Established:
          state.callState = CallState.ESTABLISHED
          currentCall.startTime = new Date()
          startDurationTimer()
          attachRemoteMedia(currentSession)
          watchMedia(currentSession)
          break

        case SessionState.Terminating:
          // Transitional state — do nothing, wait for Terminated
          break

        case SessionState.Terminated:
          if (session === currentSession && consultSession) {
            if (consult.state === 'talking' || consult.state === 'connecting') {
              promoteConsult()
              return
            }
            // Transferred, or the caller gave up while the other phone rang.
            const joined = consult.state === 'joining'
            const second = consultSession
            clearConsult()
            if (!joined) {
              endSession(second)
              state.callError = 'The caller hung up before you could transfer them.'
            }
          }
          stopDurationTimer()
          detachRemoteMedia()
          state.callState = CallState.TERMINATED
          session = null
          setTimeout(() => {
            if (session) return // another call came in meanwhile
            state.callState = CallState.IDLE
            resetCallInfo()
          }, 1500)
          break
      }
    })
  }

  /**
   * Make an outbound call
   */
  async function call(number) {
    if (state.callState !== CallState.IDLE) {
      console.warn('[SIP] Already on a call')
      return false
    }

    if (!userAgent) {
      console.error('[SIP] UserAgent not initialized')
      return false
    }

    console.log('[SIP] Calling:', number)
    state.callState = CallState.DIALING

    currentCall.id = Date.now().toString()
    currentCall.remoteNumber = number
    currentCall.direction = 'outbound'
    currentCall.startTime = null
    currentCall.duration = 0

    try {
      // If using bound device, initiate call via server
      if (state.audioMode !== AudioMode.SOFTPHONE) {
        console.log('[SIP] Initiating call through bound device:', state.boundDevice?.name)
        // Server API would handle this — no SIP.js involved for hardware devices
        return false
      }

      // Create SIP INVITE via SIP.js
      const target = UserAgent.makeURI(`sip:${number}@${config.domain}`)
      if (!target) {
        throw new Error(`Invalid target URI: ${number}@${config.domain}`)
      }

      session = new Inviter(userAgent, target, {
        sessionDescriptionHandlerOptions: {
          constraints: { audio: true, video: false }
        }
      })

      // Listen for state changes
      setupSessionStateListener(session)

      // Send the INVITE; a refusal says why.
      await session.invite({
        requestDelegate: {
          onReject: (response) => {
            const why = callRefused(response.message.statusCode)
            if (why) state.callError = why
          }
        }
      })

      return true

    } catch (error) {
      console.error('[SIP] Call failed:', error)
      state.callState = CallState.IDLE
      state.error = mediaError(error)
      session = null
      return false
    }
  }

  /**
   * Answer an incoming call
   */
  async function answer() {
    if (state.callState !== CallState.RINGING || currentCall.direction !== 'inbound') {
      return false
    }

    if (!session) {
      console.error('[SIP] No session to answer')
      return false
    }

    if (currentCall.answering) return true
    currentCall.answering = true
    console.log('[SIP] Answering call')

    try {
      await session.accept({
        sessionDescriptionHandlerOptions: {
          constraints: { audio: true, video: false }
        }
      })
      return true
    } catch (error) {
      console.error('[SIP] Answer failed:', error)
      currentCall.answering = false
      state.error = mediaError(error)
      return false
    }
  }

  /**
   * Reject an incoming call
   */
  async function reject() {
    if (state.callState !== CallState.RINGING || currentCall.direction !== 'inbound') {
      return false
    }

    if (!session) return false

    console.log('[SIP] Rejecting call')
    try {
      session.reject()
      session = null
      state.callState = CallState.IDLE
      resetCallInfo()
      return true
    } catch (error) {
      console.error('[SIP] Reject failed:', error)
      return false
    }
  }

  /**
   * Hang up current call
   */
  async function hangup() {
    if (state.callState === CallState.IDLE) return false
    if (consultSession) {
      const second = consultSession
      clearConsult()
      endSession(second)
    }
    if (!session) {
      // No active session — just reset state
      stopDurationTimer()
      detachRemoteMedia()
      state.callState = CallState.IDLE
      resetCallInfo()
      return true
    }

    console.log('[SIP] Hanging up')

    try {
      switch (session.state) {
        case SessionState.Initial:
        case SessionState.Establishing:
          // Outbound call not yet established
          if (currentCall.direction === 'outbound') {
            session.cancel()
          } else {
            session.reject()
          }
          break

        case SessionState.Established:
          session.bye()
          break

        default:
          // Already terminating/terminated
          break
      }
    } catch (error) {
      console.warn('[SIP] Hangup error:', error.message)
    }

    // State changes will be handled by the session state listener
    // but force cleanup if needed
    stopDurationTimer()
    detachRemoteMedia()

    return true
  }

  /**
   * Toggle mute
   */
  function toggleMute() {
    if (!session) return currentCall.muted

    currentCall.muted = !currentCall.muted
    console.log('[SIP] Mute:', currentCall.muted)
    setMicrophone(consultSession || session, !currentCall.muted)

    return currentCall.muted
  }

  // setMicrophone turns what one call hears from the microphone on or off.
  function setMicrophone(target, on) {
    try {
      target?.sessionDescriptionHandler?.peerConnection?.getSenders().forEach(sender => {
        if (sender.track?.kind === 'audio') sender.track.enabled = on
      })
    } catch (error) {
      console.warn('[SIP] Microphone toggle error:', error.message)
    }
  }

  // reinvite changes a call that's already up, and waits for the other end to
  // agree. Until it has, any further change to the call is refused.
  function reinvite(target, options) {
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => reject(new Error('no answer')), 10000)
      const settle = (fn, value) => { clearTimeout(timer); fn(value) }
      target.stateChange.addListener((s) => {
        if (s === SessionState.Terminated) settle(reject, new Error('the call ended'))
      })
      target.invite({
        ...options,
        requestDelegate: {
          onAccept: () => settle(resolve),
          onReject: (response) => settle(reject, new Error(`refused (${response.message.statusCode})`))
        }
      }).catch((error) => settle(reject, error))
    })
  }

  /**
   * Toggle hold
   */
  async function toggleHold() {
    if (state.callState !== CallState.ESTABLISHED && state.callState !== CallState.HOLDING) {
      return false
    }

    if (!session) return false

    try {
      const sdh = session.sessionDescriptionHandler
      if (!sdh || !sdh.peerConnection) return false

      const pc = sdh.peerConnection

      if (currentCall.onHold) {
        // Unhold: set all transceivers back to sendrecv
        pc.getTransceivers().forEach(transceiver => {
          if (transceiver.direction === 'sendonly' || transceiver.direction === 'inactive') {
            transceiver.direction = 'sendrecv'
          }
        })

        // Send re-INVITE to notify remote end
        const options = {
          sessionDescriptionHandlerModifiers: [
            (description) => {
              // Replace sendonly/inactive with sendrecv in SDP
              description.sdp = description.sdp.replace(/a=sendonly/g, 'a=sendrecv')
              description.sdp = description.sdp.replace(/a=inactive/g, 'a=sendrecv')
              return Promise.resolve(description)
            }
          ]
        }
        await reinvite(session, options)

        currentCall.onHold = false
        state.callState = CallState.ESTABLISHED
        console.log('[SIP] Call resumed')
      } else {
        // Hold: set all transceivers to sendonly
        pc.getTransceivers().forEach(transceiver => {
          if (transceiver.direction === 'sendrecv') {
            transceiver.direction = 'sendonly'
          }
        })

        // Send re-INVITE to notify remote end
        const options = {
          sessionDescriptionHandlerModifiers: [
            (description) => {
              // Replace sendrecv with sendonly in SDP
              description.sdp = description.sdp.replace(/a=sendrecv/g, 'a=sendonly')
              return Promise.resolve(description)
            }
          ]
        }
        await reinvite(session, options)

        currentCall.onHold = true
        state.callState = CallState.HOLDING
        console.log('[SIP] Call on hold')
      }
    } catch (error) {
      console.warn('[SIP] Hold toggle error:', error.message)
    }

    return currentCall.onHold
  }

  /**
   * Send DTMF tone
   */
  function sendDtmf(tone) {
    const target = consultSession || session
    if (!target || target.state !== SessionState.Established) return false

    try {
      // In the audio stream (RFC 4733), as desk phones send them: the switch
      // ignores digits sent as SIP INFO.
      const pc = target.sessionDescriptionHandler?.peerConnection
      const sender = pc?.getSenders().find(s => s.dtmf?.canInsertDTMF)?.dtmf
      if (!sender) return false
      // insertDTMF replaces what's still waiting to be sent, so keep it.
      sender.insertDTMF(sender.toneBuffer + tone, 160, 80)
      return true
    } catch (error) {
      console.warn('[SIP] DTMF error:', error.message)
      return false
    }
  }

  /**
   * Transfer call (blind transfer via SIP REFER)
   */
  async function transfer(targetNumber) {
    if (state.callState !== CallState.ESTABLISHED && state.callState !== CallState.HOLDING) return false
    if (!session || consultSession) return false

    console.log('[SIP] Transferring to:', targetNumber)

    try {
      const target = UserAgent.makeURI(`sip:${targetNumber}@${config.domain}`)
      if (!target) {
        throw new Error(`Invalid transfer target: ${targetNumber}`)
      }
      await session.refer(target)
      return true
    } catch (error) {
      console.error('[SIP] Transfer failed:', error)
      state.error = error.message
      return false
    }
  }

  // ============================================
  // ATTENDED TRANSFER
  // ============================================

  function clearConsult() {
    consultSession = null
    consult.state = null
    consult.number = ''
  }

  // endSession hangs up one call, whatever stage it's at.
  function endSession(target) {
    try {
      if (target.state === SessionState.Established) target.bye()
      else if (target.state === SessionState.Initial || target.state === SessionState.Establishing) target.cancel()
    } catch (error) {
      console.warn('[SIP] Hangup error:', error.message)
    }
  }

  // backToCaller resumes the first call once the second has gone.
  async function backToCaller() {
    if (!session || session.state !== SessionState.Established) return
    if (currentCall.onHold) await toggleHold()
    setMicrophone(session, !currentCall.muted)
    attachRemoteMedia(session)
  }

  // promoteConsult carries on with the consulted person when the first
  // caller hangs up.
  function promoteConsult() {
    stopDurationTimer()
    session = consultSession
    currentCall.id = Date.now().toString()
    currentCall.remoteNumber = consult.number
    currentCall.remoteName = ''
    currentCall.direction = 'outbound'
    currentCall.onHold = false
    currentCall.duration = 0
    currentCall.startTime = new Date()
    clearConsult()
    setupSessionStateListener(session)
    watchMedia(session)
    startDurationTimer()
    state.callState = CallState.ESTABLISHED
    state.callError = "The caller hung up. You're still on with " + currentCall.remoteNumber + '.'
  }

  /**
   * Start an attended transfer: hold the call and ring someone else.
   */
  async function startConsult(targetNumber) {
    if (state.callState !== CallState.ESTABLISHED && state.callState !== CallState.HOLDING) return false
    if (!session || consultSession) return false

    const target = UserAgent.makeURI(`sip:${targetNumber}@${config.domain}`)
    if (!target) {
      state.error = `Invalid transfer target: ${targetNumber}`
      return false
    }
    if (!currentCall.onHold && !(await toggleHold())) {
      state.error = "The caller couldn't be put on hold."
      return false
    }
    if (!session) return false // they hung up meanwhile
    // The caller must not hear the second call, whatever hold does.
    setMicrophone(session, false)

    const second = new Inviter(userAgent, target, {
      sessionDescriptionHandlerOptions: { constraints: { audio: true, video: false } }
    })
    consultSession = second
    consult.state = 'calling'
    consult.number = targetNumber

    let refused = null
    second.stateChange.addListener((newState) => {
      if (consultSession !== second) return // cancelled, joined, or now the main call
      if (newState === SessionState.Established) {
        consult.state = 'connecting'
        attachRemoteMedia(second)
        setMicrophone(second, !currentCall.muted)
        // Answered isn't enough to transfer: until the audio connects, the
        // phone system still counts this call as dialling. Joining it then
        // drops them and strands the caller, and is reported as a success.
        const pc = second.sessionDescriptionHandler?.peerConnection
        const audioChanged = () => {
          if (consultSession !== second) return
          if (pc.connectionState === 'connected' && consult.state === 'connecting') {
            consult.state = 'talking'
          } else if (pc.connectionState === 'failed') {
            refused = 'No audio could get through to them. Your network may be blocking it.'
            endSession(second)
          }
        }
        pc?.addEventListener('connectionstatechange', audioChanged)
        if (pc) audioChanged()
      } else if (newState === SessionState.Terminated) {
        if (consult.state === 'joining') return // completeConsult decides
        const otherwise = consult.state !== 'calling' ? 'They hung up.' : "They didn't answer."
        clearConsult()
        // onReject, which knows why, runs just after this.
        Promise.resolve().then(async () => {
          await backToCaller()
          if (!session || session.state !== SessionState.Established) return
          state.callError = `${refused || otherwise} ` + (currentCall.onHold
            ? 'The caller is still on hold.'
            : "You're back with the caller.")
        })
      }
    })

    try {
      await second.invite({
        requestDelegate: {
          onReject: (response) => { refused = callRefused(response.message.statusCode) }
        }
      })
      return true
    } catch (error) {
      console.error('[SIP] Second call failed:', error)
      state.error = mediaError(error)
      if (consultSession === second) {
        clearConsult()
        await backToCaller()
      }
      return false
    }
  }

  /**
   * Give up on an attended transfer and go back to the caller.
   */
  async function cancelConsult() {
    if (!consultSession || consult.state === 'joining') return false
    const second = consultSession
    clearConsult()
    endSession(second)
    await backToCaller()
    return true
  }

  /**
   * Join the caller to the person consulted, and leave.
   */
  async function completeConsult() {
    if (!session || !consultSession || consult.state !== 'talking') return false
    const first = session
    const second = consultSession
    consult.state = 'joining'

    // The phone system says how it went in a NOTIFY, then hangs up both of
    // our calls.
    const joined = await new Promise((resolve) => {
      const timer = setTimeout(() => resolve(false), 10000)
      const done = (ok) => { clearTimeout(timer); resolve(ok) }
      first.stateChange.addListener((s) => { if (s === SessionState.Terminated) done(true) })
      first.refer(second, {
        requestDelegate: { onReject: () => done(false) },
        onNotify: (notification) => {
          notification.accept()
          const code = Number(/^SIP\/2\.0 (\d{3})/.exec(notification.request.body || '')?.[1])
          if (code >= 200) done(code < 300)
        }
      }).catch(() => done(false))
    })

    if (joined) {
      // It ends both calls itself; make sure of it.
      setTimeout(() => {
        for (const s of [second, first]) if (s.state === SessionState.Established) endSession(s)
      }, 2000)
      return true
    }
    state.error = "The transfer didn't go through."
    if (consultSession === second) {
      if (second.state === SessionState.Established) {
        consult.state = 'talking'
      } else {
        clearConsult()
        await backToCaller()
      }
    }
    return false
  }

  // ============================================
  // INCOMING CALL HANDLING
  // ============================================

  function handleIncomingCall(invitation) {
    console.log('[SIP] Incoming call from:', invitation.remoteIdentity?.uri?.user)

    // If already on a call, reject the new one
    if (session && state.callState !== CallState.IDLE) {
      console.log('[SIP] Busy — rejecting incoming call')
      invitation.reject({ statusCode: 486, reasonPhrase: 'Busy Here' })
      return
    }

    session = invitation
    resetCallInfo()

    currentCall.id = Date.now().toString()
    currentCall.remoteNumber = invitation.remoteIdentity?.uri?.user || 'Unknown'
    currentCall.remoteName = invitation.remoteIdentity?.displayName || ''
    currentCall.direction = 'inbound'
    // Set when a push woke this app for the call (sw.js).
    currentCall.wake = invitation.request?.getHeader('X-Callsign-Wake') || ''

    state.callState = CallState.RINGING // phone.js rings

    invitation.delegate = {
      onCancel: ({ request }) => {
        // Answered on another phone, the switch says so: not missed.
        if (/cause=200\b/.test(request.getHeader('Reason') || '')) return
        state.missed = { name: currentCall.remoteName, number: currentCall.remoteNumber }
      }
    }

    // Listen for session state changes
    setupSessionStateListener(invitation)
  }

  // ============================================
  // HELPER FUNCTIONS
  // ============================================

  function startDurationTimer() {
    durationInterval = setInterval(() => {
      if (currentCall.startTime) {
        currentCall.duration = Math.floor((Date.now() - currentCall.startTime.getTime()) / 1000)
      }
    }, 1000)
  }

  function stopDurationTimer() {
    if (durationInterval) {
      clearInterval(durationInterval)
      durationInterval = null
    }
  }

  function resetCallInfo() {
    currentCall.id = null
    currentCall.remoteNumber = ''
    currentCall.remoteName = ''
    currentCall.direction = null
    currentCall.startTime = null
    currentCall.duration = 0
    currentCall.muted = false
    currentCall.onHold = false
    currentCall.answering = false
    currentCall.wake = ''
  }

  function formatDuration(seconds) {
    const mins = Math.floor(seconds / 60)
    const secs = seconds % 60
    return `${mins.toString().padStart(2, '0')}:${secs.toString().padStart(2, '0')}`
  }

  // forget clears the signed-in person's details, for the next one.
  function forget() {
    Object.assign(config, { server: '', domain: '', extension: '', password: '', displayName: '', authToken: '', userId: null, extensionId: null })
    Object.assign(state, { boundDevice: null, audioMode: AudioMode.SOFTPHONE, registeredDevices: [], error: null, callError: null, missed: null, refused: false })
  }

  // The SIP Call-ID of the connected call, by which the server finds it.
  function sipCallId() {
    return session?.dialog?.callId || ''
  }

  // ============================================
  // COMPUTED / GETTERS
  // ============================================

  const isConnected = computed(() =>
    state.connectionState === SipState.CONNECTED ||
    state.connectionState === SipState.REGISTERED
  )

  const isOnCall = computed(() =>
    state.callState !== CallState.IDLE &&
    state.callState !== CallState.TERMINATED
  )

  const canCall = computed(() =>
    isConnected.value &&
    state.callState === CallState.IDLE
  )

  const formattedDuration = computed(() => formatDuration(currentCall.duration))

  // ============================================
  // EXPORT
  // ============================================

  return {
    // State
    state,
    currentCall,
    consult,
    config,

    // Computed
    isConnected,
    isOnCall,
    canCall,
    formattedDuration,

    // Methods
    initialize,
    fetchWebRTCConfig,
    connect,
    disconnect,
    drop,
    bindToDevice,
    unbindDevice,
    provisionWebClient,
    call,
    answer,
    reject,
    hangup,
    toggleMute,
    toggleHold,
    sendDtmf,
    transfer,
    startConsult,
    cancelConsult,
    completeConsult,
    sipCallId,
    forget,
    formatDuration
  }
}

// Singleton instance for global use
let sipServiceInstance = null

export function getSipService() {
  if (!sipServiceInstance) {
    sipServiceInstance = useSipService()
  }
  return sipServiceInstance
}

export default {
  useSipService,
  getSipService,
  SipState,
  CallState,
  AudioMode
}
