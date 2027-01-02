# Languages

CallSign's built-in prompts (voicemail, phone codes, queue positions, menus' own messages, numbers read aloud) can play in any language that has a FreeSWITCH sound pack on the server.

## Choosing one

**Call handling → Language of prompts** (`call_handling.language`), set for the system, a plan, a tenant or an extension like any other inherited setting.

- An extension hears its own language on its phone, and so does anyone leaving it a voicemail from outside.
- Callers from outside hear the tenant's.
- "The server's own" changes nothing on the call: FreeSWITCH plays its `sound_prefix` (English, Callie).
- Greetings, recordings and text to speech are what someone recorded or typed. They don't change.

The list shows the packs that are installed. If a pack is removed, calls go back to the tenant's language, then the server's.

## Installing a pack

A pack is a folder `<language>/<region>/<voice>` under `/usr/share/freeswitch/sounds`, such as `fr/ca/june`. It is listed once it has `digits` and either `ivr` or `voicemail`. No restart is needed.

- **Public packs** are at <https://files.freeswitch.org/releases/sounds/>. Unpack one inside the sounds folder:
  ```bash
  curl -fsSL https://files.freeswitch.org/releases/sounds/freeswitch-sounds-fr-ca-june-8000-1.0.51.tar.gz | tar xz -C /usr/share/freeswitch/sounds
  ```
- **In the Docker image:** build with `--build-arg EXTRA_SOUNDS="fr-ca-june-1.0.51 es-ar-mario-1.0.0"`. The container copies voices it doesn't have yet into the sounds folder when it starts.
- **A tenant's own:** the same folders under `tenants/<tenant id>/`. Only that tenant can pick it.

## Which file plays

For each prompt, the first that exists:

1. the tenant's own version, `tenants/<id>/<pack>/ivr/…` (with no language chosen, `<pack>` is `en/us/callie`);
2. the pack's;
3. the English one.

So a pack with gaps still works, and a tenant can replace a single prompt.

Both admins do that under **Audio → System prompts**. A tenant's replacement goes in its own folder. The system admin's goes into the pack, for everyone: the pack's own file is kept in `replaced/original` and a copy of the new one in `replaced/new`, which is put back at startup if the pack is installed again.

## Numbers and dates

Numbers need the language's grammar, which comes from a FreeSWITCH module, `mod_say_<language>`, and an entry for the language in FreeSWITCH's `languages` section. The image has every module and adds the entries when it starts. A FreeSWITCH installed another way may have only some; an entry can be as short as `<language name="nl" say-module="nl"><phrases><macros/></phrases></language>`.

Without both, numbers are read digit by digit in the chosen voice, and dates and amounts of money are said in English. The same happens when the voice lacks a sound the number needs, where the module can tell (Spanish for Argentina, Russian, Polish, Swedish, Hebrew and English can): FreeSWITCH would skip it and say the wrong number.

## How it works

- `models/language.go`: finds packs, resolves the setting, picks files.
- The directory (for phones) and the dialplan (for other calls) set `sound_prefix` and `sound_prefix_enforced`. Without the second, FreeSWITCH says numbers from the English pack.
- Some stock prompts are only part of a sentence ("please enter your password, followed by", "is not available"). Their words are in FreeSWITCH's `docs/phrase/phrase_en.xml`: check there before using one, and add what it's missing (`digits/pound.wav`).
- `services/esl/language.go`: `Call.Execute` swaps stock prompts and `say en …` for the call's language, so modules keep naming prompts the usual way (`ivr/ivr-welcome.wav`) and never deal with languages.

## Limits

- Conference rooms' own announcements follow the first caller's language, without the English fallback for missing prompts.
- Many voices are 8 kHz only and incomplete. Of the public packs, Spanish (Argentina), Mario has no menu or queue prompts, so those play in English.
- The browser portals are in English.
