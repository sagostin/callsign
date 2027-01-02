// Countries by calling code, for choosing where a company may call. Countries
// that share +1 with the United States and Canada go by their area codes.
const CODES = `US:1 BS:1242 BB:1246 AI:1264 AG:1268 VG:1284 VI:1340 KY:1345 BM:1441 GD:1473 TC:1649 MS:1664 SX:1721 LC:1758 DM:1767 VC:1784
DO:1809,1829,1849 TT:1868 KN:1869 JM:1876,1658 EG:20 MA:212 DZ:213 TN:216 LY:218 GM:220 SN:221 MR:222 ML:223 GN:224 CI:225 BF:226 NE:227 TG:228 BJ:229
MU:230 LR:231 SL:232 GH:233 NG:234 TD:235 CF:236 CM:237 CV:238 ST:239 GQ:240 GA:241 CG:242 CD:243 AO:244 GW:245 IO:246 SC:248 SD:249 RW:250 ET:251
SO:252 DJ:253 KE:254 TZ:255 UG:256 BI:257 MZ:258 ZM:260 MG:261 RE:262 ZW:263 NA:264 MW:265 LS:266 BW:267 SZ:268 KM:269 ZA:27 SH:290 ER:291 AW:297 FO:298 GL:299
GR:30 NL:31 BE:32 FR:33 ES:34 GI:350 PT:351 LU:352 IE:353 IS:354 AL:355 MT:356 CY:357 FI:358 BG:359 HU:36 LT:370 LV:371 EE:372 MD:373 AM:374 BY:375 AD:376 MC:377 SM:378
UA:380 RS:381 ME:382 XK:383 HR:385 SI:386 BA:387 MK:389 IT:39 RO:40 CH:41 CZ:420 SK:421 LI:423 AT:43 GB:44 DK:45 SE:46 NO:47 PL:48 DE:49
FK:500 BZ:501 GT:502 SV:503 HN:504 NI:505 CR:506 PA:507 PM:508 HT:509 PE:51 MX:52 CU:53 AR:54 BR:55 CL:56 CO:57 VE:58 GP:590 BO:591 GY:592 EC:593 GF:594 PY:595 MQ:596 SR:597 UY:598 CW:599
MY:60 AU:61 ID:62 PH:63 NZ:64 SG:65 TH:66 TL:670 BN:673 NR:674 PG:675 TO:676 SB:677 VU:678 FJ:679 PW:680 WF:681 CK:682 NU:683 WS:685 KI:686 NC:687 TV:688 PF:689 TK:690 FM:691 MH:692
RU:73,74,78,79 KZ:76,77 JP:81 KR:82 VN:84 KP:850 HK:852 MO:853 KH:855 LA:856 CN:86 BD:880 TW:886 TR:90 IN:91 PK:92 AF:93 LK:94 MM:95
MV:960 LB:961 JO:962 SY:963 IQ:964 KW:965 SA:966 YE:967 OM:968 PS:970 AE:971 IL:972 BH:973 QA:974 BT:975 MN:976 NP:977 IR:98 TJ:992 TM:993 AZ:994 GE:995 KG:996 UZ:998`

let names
const nameOf = (iso) => {
  if (iso === 'US') return 'United States and Canada'
  try {
    names ||= new Intl.DisplayNames(undefined, { type: 'region' })
    return names.of(iso)
  } catch {
    return iso
  }
}

// [{ name, codes: ['+1876', '+1658'] }], by name.
export const callCountries = () => CODES.split(/\s+/).map((c) => {
  const [iso, codes] = c.split(':')
  return { name: nameOf(iso), codes: codes.split(',').map((d) => `+${d}`) }
}).sort((a, b) => a.name.localeCompare(b.name))

// The countries a list of codes stands for. Codes that are no country's stay
// as they are, so that saving the list keeps them.
export const placesOf = (codes, all = callCountries()) => {
  const places = all.filter((p) => p.codes.every((c) => codes.includes(c)))
  const named = places.flatMap((p) => p.codes)
  return [...places, ...codes.filter((c) => !named.includes(c)).map((c) => ({ name: c, codes: [c] }))]
}
