# Trial checklist

For trying CallSign with a real carrier and real phones, before customers use it. A test server has already shown that calls route, ring and record. What it can't show is how CallSign gets on with a carrier, a network, a desk phone and a mobile, so that is what this covers.

Work from the top. **Parts 1 to 4 have to pass** before the rest means much. Print it, or copy it into a page your team can tick.

**You need**

- A Linux server with a public address, and a domain name that points at it.
- One trunk from a carrier, with at least one phone number you can spare.
- Two desk phones of the make you sell most, ideally on a real customer-type network.
- An iPhone, an Android phone, and a computer with a headset.
- An outside phone, such as your own mobile, to call from and to.

Use a spare number and made-up people. Don't move a live customer or their number yet.

## 1. Server

These steps use `pbx.example.com`; put your own domain in its place.

- [ ] **Open the firewall** for these, and close everything else. The database, the API (8080) and FreeSWITCH's control port (8021) must not be reachable from outside.

  | Port | For | From |
  |---|---|---|
  | 80, 443 TCP | The website and the browser phone | Anywhere |
  | 5060 UDP and TCP, 5061 TCP | Desk phones (5061 is TLS) | Where the phones are |
  | 5080 UDP and TCP | The carrier | The carrier's addresses |
  | 16384–32768 UDP | Sound | Anywhere |

- [ ] **Install.** Run `./configure.sh`. Give it the domain, turn on SSL, give your country, and let it run FreeSWITCH in Docker. If the server's own address is private (many clouds, or behind a router), it asks for the public one: without it, calls have sound one way or none. Let it start the services. The first build takes 15 to 40 minutes.
- [ ] `https://pbx.example.com` opens without a warning. The certificate, and its renewals, are automatic, for the website and for phones over TLS.
- [ ] **Sign in** at `https://pbx.example.com/admin/login` with the password `configure.sh` showed, change it, and turn on two-step sign-in.
- [ ] **System → Servers** shows FreeSWITCH and the ESL connection up.
- [ ] **System → Backups:** make a backup. Keep a copy of `.env` somewhere else; a restore needs its keys.

## 2. Tenant and carrier

- [ ] **Tenants → Create Tenant.** Make one tenant with extensions 101 to 105, voicemail, and an administrator. Its SIP domain has to point at this server too: phones use it to find the server, and its people can open `https://` and that domain for the portal. The first visit takes a few seconds while it gets a certificate.
- [ ] **Trunks → Add Trunk**, with what the carrier gave you. If they know you by your address and not by a password, give them the server's public address and port **5080**.
- [ ] If the carrier calls you from more addresses than the one you send to, add them on the trunk. Their support page usually lists them.
- [ ] The trunk shows as connected or registered on **Trunks**, and is still so an hour later.
- [ ] **System Routing → Outbound:** the usual routes go out on the new trunk.
- [ ] **Numbers:** add your number on that trunk, give it to the tenant, and in the tenant send it to extension 101.

## 3. Calls with the carrier

Register one desk phone first (part 4), or use the browser phone. Hold each call for 30 seconds and listen from both ends.

| ☐ | Do this | It should |
|---|---|---|
| ☐ | Call the number from your mobile | Ring 101, show your mobile's number, and sound clear both ways |
| ☐ | Call your mobile from 101 | Ring within a few seconds, show the tenant's number, and sound clear both ways |
| ☐ | Hang up from the mobile, then on another call from the desk phone | End both sides at once, each time |
| ☐ | Stay on one call for 20 minutes | Not drop, and still sound clear. Carriers often check a call at 15 minutes |
| ☐ | Put a caller on hold for 2 minutes, then return | Play them music, then sound both ways |
| ☐ | Call a bank or other phone menu and press keys | The menu hears every key |
| ☐ | Call your number and press keys in one of your own IVR menus | CallSign hears every key |
| ☐ | Call a busy number, and one that doesn't exist | Give a busy tone or message, not silence |
| ☐ | Call long distance, toll-free, and abroad if you allow it | Go through, or be refused if the class of service says so |
| ☐ | Two calls in and two out at once | All connect; check the number of calls your carrier allows |
| ☐ | Forward 101 to your mobile, then call the number from another phone | Ring the mobile, with sound both ways; note which number it shows |
| ☐ | Turn the trunk off, call out, then turn it on again | Fail quickly, then work again without a restart |

Afterwards, open some of them under **Call History**. The numbers, times and **Call journey** should match what you did.

## 4. Desk phones

- [ ] **Devices → Add Device** with the phone's MAC address, model and extension.
- [ ] Put the address from **Provisioning** into the phone's web page and restart it. It fetches its settings and shows as registered under **Devices**. **Devices → Signed In** shows the address and connection it uses.
- [ ] If the site has an analog gateway, set it up as in [Gateways with many ports](SETUP_AND_USAGE.md#gateways-with-many-ports) with two or three ports first. Compare the preview with a file exported from the gateway, then call in and out on each port.
- [ ] The name, time zone and date on its screen are right.
- [ ] Calls between two desk phones sound clear both ways.
- [ ] A blind transfer and an attended transfer of an outside caller both work with the phone's own keys.
- [ ] On **Device Profiles**, give the phones' profile four keys: a busy lamp for 102, parking slot 1, do not disturb with the extension left empty, and a speed dial to your mobile. Restart the phones. Each key shows its label, its lamp follows, and pressing it works.
- [ ] A lamp key for a colleague lights when they're on a call, and goes out after.
- [ ] The message lamp lights for a new voicemail, and goes out once it's heard.
- [ ] Unplug the phone for 10 minutes, then plug it in. It comes back by itself and rings.
- [ ] Leave it untouched overnight behind the customer's router. It still rings in the morning.
- [ ] A change made under **Devices** reaches the phone after **Resync**.

## 5. Browser phone and app

People sign in at `https://pbx.example.com` with their extension, such as `101@` and the tenant's SIP domain. Set the **Portal password** on the extension first.

| ☐ | Do this | It should |
|---|---|---|
| ☐ | Sign in on the computer and open the dialer | Show **Ready** |
| ☐ | Call your mobile with a headset, and be called back | Sound clear both ways |
| ☐ | Install it from **Settings → App & Notifications** and turn notifications on | Open in its own window |
| ☐ | Minimise it and call 101 | Ring aloud and show a notification; **Answer** on it connects the call |
| ☐ | Close the app and call 101, on a computer, an Android phone and an iPhone (Home Screen) | Show the call within a few seconds; **Answer** opens the app and connects it, with sound both ways |
| ☐ | The same with the phone locked for an hour, and the next morning | Still ring |
| ☐ | Close the app and press **Decline**; then let one ring out | Stop the ringing; then show a missed call |
| ☐ | Answer a call on the desk phone while the app rings too | Stop ringing, with no missed call notification |
| ☐ | Move the computer from Wi-Fi to cable, or put it to sleep and wake it | Show **Ready** again within a minute |
| ☐ | Install it on the iPhone and on the Android phone, and make a call each way | Work with the app on screen |
| ☐ | On both, lock the screen for 5 minutes, then call | Probably not ring: that's a known limit. Note what happens |
| ☐ | Call from a mobile network, and from a strict office or hotel network | If it connects without sound, you need a TURN server (`TURN_SERVERS`) |

## 6. Everyday features

- [ ] An unanswered call goes to voicemail. The email arrives with the recording, and isn't in the spam folder.
- [ ] A ring group rings a desk phone and an app together, and the first to answer gets the call.
- [ ] Business hours: a call after hours goes where it should. **Try a call** on the extension's **Call Handling** agrees.
- [ ] A recorded call plays back under **Call Recordings**, with both people on it.
- [ ] Park a call with `*56` and pick it up from another phone.
- [ ] If you sell them: a fax each way, and a text each way.

## 7. Emergency calls

**Never call the real emergency number just to test.** Arrange it with your carrier or the local call centre first.

- [ ] Each tenant has a **Location** with its real address, and the callback number is registered to that address with the carrier.
- [ ] In North America, call `933` if your carrier supports it. It reads back the address and number on file without reaching emergency services. Do it from a desk phone and from the app.
- [ ] Elsewhere, ask the carrier how they want it tested.
- [ ] **Dial Plan Viewer:** enter your emergency number from an extension and see that it leaves on the right trunk.

## 8. When things go wrong

- [ ] Restart the server while nobody is on a call. Everything comes back by itself: the website, the trunk, the phones, the app.
- [ ] Restore the backup onto a spare server, following [Backups and restore](SETUP_AND_USAGE.md#7-backups-and-restore).
- [ ] After a few days, look at **System → Security** and **System Logs**. Strangers trying passwords are normal; blocking your own phones or carrier isn't.

## If something fails

Write down, for each one:

1. The time, with the time zone, and both numbers.
2. What you did, what you expected, and what happened. For sound: who couldn't hear whom.
3. The phone's make and model, or the browser.
4. The call's **Call journey** and **Call ID**, from **Call History**.

**System Logs** can show only one call's lines, and **Download** saves them. Look through them before sending: they contain phone numbers and addresses.

| What you see | Look first at |
|---|---|
| Calls out fail at once | The trunk's sign-in, and whether the carrier wants numbers written another way |
| Calls in never arrive | Port 5080, and the addresses the carrier calls from |
| Sound one way, or none | The public address (part 1), and the sound ports |
| The call drops at the same moment each time | The carrier's session timers, or the customer's router |
| A desk phone works, then stops ringing | The customer's router forgetting it; turn off SIP ALG there |
| The dialer says **Failed** | That the page's address is `https://`, and that `docker compose ps` shows FreeSWITCH healthy |

## Ready for a first customer when

- Parts 1 to 4 and part 7 pass, with nothing skipped.
- The phones and the trunk have stayed up for a week.
- A backup has been restored once.
- Everyone knows whom to call if the phones stop, and you can send the number back to the old system quickly.
