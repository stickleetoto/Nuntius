import { MINUTE } from './range.ts'
import type { Category } from './url.ts'

export type Lang = 'en' | 'ko'

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`

const en = {
  skip: 'Skip to content',
  views: 'Views',
  devices: 'Devices',
  incidents: 'Incidents',
  compare: 'Compare',
  language: 'Language',
  refresh: 'Refresh',
  updated: (time: string) => `Updated ${time}`,
  neverUpdated: 'Not loaded yet',
  loading: 'Loading…',
  lostTitle: 'No connection to the hub',
  lostText: (time: string) => `Everything below is from ${time} and may have changed since.`,
  lostNothing: 'Nothing has been loaded yet. Check that nuntius hub serve --web is still running.',
  retrying: 'Trying again every 15 seconds.',
  asOf: (label: string, time: string) => `${label} at ${time}`,
  failed: 'This part could not be loaded.',
  footer: (version: string, zone: string) => `Nuntius ${version}. Read-only. Times are local (${zone}).`,
  licenses: 'Licenses',

  category: { ok: 'OK', late: 'Delayed', missing: 'Missing', unknown: 'Unknown', revoked: 'Revoked' } satisfies Record<Category, string>,
  connection: {
    fresh: 'OK', delayed: 'Delayed', missing: 'Missing', never_reported: 'Never reported', uncertain: 'Time unclear', revoked: 'Revoked',
  } as Record<string, string>,

  headlineAffected: (n: number) => plural(n, 'device needs attention', 'devices need attention'),
  headlineFine: (n: number) => (n === 1 ? 'The only device is reporting' : `All ${n} devices are reporting`),
  headlineNoMatch: 'No device matches these filters',
  headlineEmpty: 'No devices yet',
  emptyHelp: 'Create a code on the hub with nuntius hub code NAME, then enroll the device with it.',
  affected: 'Affected now',
  neverReported: (n: number) => `${plural(n, 'device has', 'devices have')} never reported.`,
  noReportSince: (when: string, age: string) => `No report since ${when} (${age})`,
  lateSince: (when: string, age: string) => `Last report ${when} (${age} ago), later than planned`,
  uncertainSince: 'The last report is dated in the future. The clock of the hub was set back.',
  incidentSince: (rule: string, target: string, when: string, age: string) => `${rule} on ${target} since ${when} (${age})`,
  noDataNow: 'no data now',
  showAll: (n: number) => `Show all ${n}`,

  filters: 'Filters',
  group: 'Group',
  allGroups: 'All groups',
  noGroup: 'No group',
  state: 'State',
  allStates: 'All states',
  name: 'Name',
  find: 'Find a device',
  clear: 'Clear filters',
  byGroup: 'By group',
  total: 'Total',
  showOnly: (state: string, group: string, n: number) => `${group}, ${state}: ${n}. Show only these`,
  list: 'All devices',
  shown: (n: number, all: number) => (n === all ? plural(n, 'device', 'devices') : `${n} of ${plural(all, 'device', 'devices')}`),
  silentFirst: 'Longest silent first',
  sortBy: (name: string) => `Sort by ${name}`,
  device: 'Device',
  platform: 'Platform',
  lastReport: 'Last report',
  notes: 'Notes',
  never: 'Never',
  added: (age: string) => `added ${age} ago`,
  ago: (age: string) => `${age} ago`,
  future: 'in the future',
  unknown: 'Unknown',
  clockWarning: (offset: string) => `Its clock differs by about ${offset}`,
  certificateExpired: 'Its certificate expired, enroll it again',
  openIncidents: (n: number) => plural(n, 'incident', 'incidents'),

  back: 'All devices',
  notEnrolled: 'This device is not enrolled at this hub.',
  interval: 'Reports every',
  observedAt: 'State observed',
  toolVersion: 'Agent version',
  clockOffset: 'Clock difference',
  reports: 'Stored reports',
  certificate: 'Certificate valid until',
  latest: 'Latest report',
  latestOld: (when: string) => `As reported ${when}. The device may have changed since.`,
  nothingReported: 'This device never reported, so nothing is known about its network.',
  links: 'Links',
  link: 'Link',
  kind: 'Type',
  mtu: 'MTU',
  up: 'Up',
  down: 'Down',
  defaultRoute: 'Default route',
  routes: 'Routes and DNS',
  ipv4Route: 'IPv4 default route',
  ipv6Route: 'IPv6 default route',
  dnsServers: 'DNS servers',
  via: (link: string) => `through ${link}`,
  viaUnknown: 'link unknown',
  none: 'None',
  warnings: 'Collection warnings',
  noWarnings: 'The latest report is complete.',
  kinds: { ethernet: 'Ethernet', wifi: 'Wi-Fi', tunnel: 'Tunnel or VPN', loopback: 'Loopback', virtual: 'Virtual', other: 'Other' } as Record<string, string>,
  presence: { present: 'Present', absent: 'None', unknown: 'Unknown' } as Record<string, string>,
  fields: {
    'routes.ipv4': 'IPv4 default route', 'routes.ipv6': 'IPv6 default route', 'routes.ipv4.link': 'Link of the IPv4 default route',
    'routes.ipv6.link': 'Link of the IPv6 default route', dns: 'DNS servers',
  } as Record<string, string>,
  reasons: {
    collector_failed: 'could not be read on the device', not_reported: 'was not reported', unresolved: 'could not be matched to a link',
  } as Record<string, string>,

  quality: 'Latency and loss',
  target: 'Target',
  noSeries: 'No measurements in this period.',
  noHistory: 'This hub does not keep measurements.',
  range: 'Period',
  rangeName: (hours: number) => (hours === 24 ? '24 h' : hours % 24 === 0 ? `${hours / 24} d` : `${hours} h`),
  zoomIn: 'Zoom in',
  zoomOut: 'Zoom out',
  earlier: 'Earlier',
  later: 'Later',
  live: 'Back to now',
  latency: 'Latency',
  loss: 'Loss',
  lossUnit: '% of attempts',
  median: 'Median',
  highest: 'highest',
  p95: '95th percentile',
  spread: (raw: boolean): string => (raw ? 'Lowest to highest' : 'Lowest to 95th percentile'),
  noData: 'No measurements',
  partial: 'Incomplete hour',
  allFailed: 'All attempts failed',
  ongoingIncident: 'Incident',
  perHour: 'One point per hour, median and percentile within 5%',
  perMeasurement: 'Every measurement',
  attempts: 'Attempts',
  failedOf: (failed: number, attempts: number) => `${failed} of ${attempts} failed`,
  inPeriod: 'Whole period',
  noDataHere: 'No measurements at this time',
  missingMinutes: (n: number) => `${plural(n, 'minute', 'minutes')} without data`,
  truncated: 'Too many measurements to show at once. Choose a shorter period to see the rest.',
  damaged: (n: number) => `${plural(n, 'damaged entry was', 'damaged entries were')} skipped.`,
  chartHelp: 'Drag across a chart to zoom. With the keyboard: arrow keys move, + and - zoom, Escape leaves.',
  chartLabel: (what: string, device: string, target: string) => `${what}, ${device}, target ${target}`,
  asTable: 'Show as table',
  time: 'Time',
  more: 'Show more',
  compareWith: 'Compare with another device',
  incidentsHere: 'Incidents in this period',

  compareTitle: 'Compare two devices',
  compareHelp: 'Both devices always show the same target and period.',
  first: 'First device',
  second: 'Second device',
  choose: 'Choose a device',
  chooseTwo: 'Choose two different devices.',
  onlyOne: (name: string) => `only ${name}`,

  ongoing: 'Ongoing',
  recovered: 'Recovered',
  noOngoing: 'No ongoing incidents.',
  noRecovered: 'No recovered incidents.',
  incidentsFailed: 'Incidents could not be loaded, so devices with an incident may be missing below.',
  incidentsMissing: 'This version of the hub does not record incidents.',
  incidentsMissingHelp: 'Devices that stopped reporting are listed under Devices.',
  incidentState: { open: 'Open', acknowledged: 'Acknowledged', recovered: 'Recovered' } as Record<string, string>,
  rule: 'Rule',
  since: 'Since',
  lasted: 'Lasted',
  period: 'Period',
  openGraph: 'Show graph',
  lastSeen: (when: string) => `last seen ${when}`,
  goneDevice: 'Removed device',

  seconds: (n: number) => `${n} s`,
  minutes: (n: number) => `${n} min`,
  hours: (n: number) => `${n} h`,
  daysShort: (n: number) => `${n} d`,
}

export type Text = typeof en

const ko: Text = {
  skip: '본문으로 건너뛰기',
  views: '화면',
  devices: '장치',
  incidents: '사건',
  compare: '비교',
  language: '언어',
  refresh: '새로고침',
  updated: (time) => `${time} 갱신`,
  neverUpdated: '아직 불러오지 않음',
  loading: '불러오는 중…',
  lostTitle: '허브와 연결이 끊겼습니다',
  lostText: (time) => `아래 내용은 ${time} 기준이며 그 뒤 바뀌었을 수 있습니다.`,
  lostNothing: '아직 불러온 내용이 없습니다. nuntius hub serve --web 이 실행 중인지 확인하세요.',
  retrying: '15초마다 다시 시도합니다.',
  asOf: (label, time) => `${time} 기준 ${label}`,
  failed: '이 부분을 불러오지 못했습니다.',
  footer: (version, zone) => `Nuntius ${version}. 읽기 전용. 현지 시각(${zone})으로 표시합니다.`,
  licenses: '라이선스',

  category: { ok: '정상', late: '보고 지연', missing: '미수신', unknown: '미확인', revoked: '해제됨' },
  connection: { fresh: '정상', delayed: '보고 지연', missing: '미수신', never_reported: '보고 없음', uncertain: '시각 불명', revoked: '해제됨' },

  headlineAffected: (n) => `확인이 필요한 장치가 ${n}대 있습니다`,
  headlineFine: (n) => `장치 ${n}대가 모두 보고하고 있습니다`,
  headlineNoMatch: '조건에 맞는 장치가 없습니다',
  headlineEmpty: '아직 장치가 없습니다',
  emptyHelp: '허브에서 nuntius hub code 이름 으로 코드를 만든 뒤 장치를 등록하세요.',
  affected: '지금 영향을 받는 장치',
  neverReported: (n) => `한 번도 보고하지 않은 장치가 ${n}대 있습니다.`,
  noReportSince: (when, age) => `${when}부터 보고 없음 (${age})`,
  lateSince: (when, age) => `마지막 보고 ${when} (${age} 전), 예정보다 늦음`,
  uncertainSince: '마지막 보고 시각이 미래입니다. 허브의 시계가 뒤로 조정되었습니다.',
  incidentSince: (rule, target, when, age) => `${target} ${rule}, ${when}부터 (${age})`,
  noDataNow: '현재 자료 없음',
  showAll: (n) => `${n}대 모두 보기`,

  filters: '필터',
  group: '그룹',
  allGroups: '모든 그룹',
  noGroup: '그룹 없음',
  state: '상태',
  allStates: '모든 상태',
  name: '이름',
  find: '장치 찾기',
  clear: '필터 지우기',
  byGroup: '그룹별 상태',
  total: '합계',
  showOnly: (state, group, n) => `${group} ${state} ${n}대만 보기`,
  list: '전체 장치',
  shown: (n, all) => (n === all ? `${n}대` : `${all}대 중 ${n}대`),
  silentFirst: '오래 보고하지 않은 순',
  sortBy: (name) => `${name} 순으로 정렬`,
  device: '장치',
  platform: '플랫폼',
  lastReport: '마지막 보고',
  notes: '참고',
  never: '없음',
  added: (age) => `${age} 전 등록`,
  ago: (age) => `${age} 전`,
  future: '미래 시각',
  unknown: '미확인',
  clockWarning: (offset) => `장치 시계가 약 ${offset} 다름`,
  certificateExpired: '인증서가 만료되어 다시 등록해야 함',
  openIncidents: (n) => `사건 ${n}건`,

  back: '전체 장치',
  notEnrolled: '이 허브에 등록되지 않은 장치입니다.',
  interval: '보고 주기',
  observedAt: '상태 관측 시각',
  toolVersion: '에이전트 버전',
  clockOffset: '시계 차이',
  reports: '저장된 보고',
  certificate: '인증서 만료',
  latest: '최근 보고',
  latestOld: (when) => `${when}에 보고된 내용입니다. 그 뒤 바뀌었을 수 있습니다.`,
  nothingReported: '한 번도 보고하지 않아 네트워크 상태를 알 수 없습니다.',
  links: '링크',
  link: '링크',
  kind: '종류',
  mtu: 'MTU',
  up: '연결됨',
  down: '끊김',
  defaultRoute: '기본 경로',
  routes: '경로와 DNS',
  ipv4Route: 'IPv4 기본 경로',
  ipv6Route: 'IPv6 기본 경로',
  dnsServers: 'DNS 서버',
  via: (link) => `${link} 경유`,
  viaUnknown: '링크 미확인',
  none: '없음',
  warnings: '수집 경고',
  noWarnings: '최근 보고에 누락된 항목이 없습니다.',
  kinds: { ethernet: '이더넷', wifi: 'Wi-Fi', tunnel: '터널 또는 VPN', loopback: '루프백', virtual: '가상', other: '기타' },
  presence: { present: '있음', absent: '없음', unknown: '미확인' },
  fields: {
    'routes.ipv4': 'IPv4 기본 경로', 'routes.ipv6': 'IPv6 기본 경로', 'routes.ipv4.link': 'IPv4 기본 경로의 링크',
    'routes.ipv6.link': 'IPv6 기본 경로의 링크', dns: 'DNS 서버',
  },
  reasons: { collector_failed: '장치에서 읽지 못함', not_reported: '보고되지 않음', unresolved: '해당 링크를 찾지 못함' },

  quality: '지연 시간과 손실',
  target: '대상',
  noSeries: '이 기간에는 측정값이 없습니다.',
  noHistory: '이 허브는 측정값을 보관하지 않습니다.',
  range: '기간',
  rangeName: (hours) => (hours === 24 ? '24시간' : hours % 24 === 0 ? `${hours / 24}일` : `${hours}시간`),
  zoomIn: '확대',
  zoomOut: '축소',
  earlier: '이전',
  later: '이후',
  live: '현재로 돌아가기',
  latency: '지연 시간',
  loss: '손실',
  lossUnit: '시도 대비 %',
  median: '중앙값',
  highest: '최댓값',
  p95: '95번째 백분위수',
  spread: (raw) => (raw ? '최솟값~최댓값' : '최솟값~95번째 백분위수'),
  noData: '측정값 없음',
  partial: '일부가 빠진 시간',
  allFailed: '모든 시도 실패',
  ongoingIncident: '사건',
  perHour: '한 시간에 한 점, 중앙값과 백분위수의 오차는 5% 이내',
  perMeasurement: '모든 측정값',
  attempts: '시도',
  failedOf: (failed, attempts) => `${attempts}회 중 ${failed}회 실패`,
  inPeriod: '기간 전체',
  noDataHere: '이 시각에는 측정값이 없음',
  missingMinutes: (n) => `${n}분 자료 없음`,
  truncated: '측정값이 많아 일부만 표시했습니다. 나머지를 보려면 기간을 줄이세요.',
  damaged: (n) => `손상된 항목 ${n}건을 건너뛰었습니다.`,
  chartHelp: '그래프 위를 끌면 확대됩니다. 키보드: 화살표로 이동, +와 -로 확대와 축소, Esc로 나가기.',
  chartLabel: (what, device, target) => `${device}의 ${what}, 대상 ${target}`,
  asTable: '표로 보기',
  time: '시각',
  more: '더 보기',
  compareWith: '다른 장치와 비교',
  incidentsHere: '이 기간의 사건',

  compareTitle: '두 장치 비교',
  compareHelp: '두 장치는 항상 같은 대상과 기간을 표시합니다.',
  first: '첫 번째 장치',
  second: '두 번째 장치',
  choose: '장치 선택',
  chooseTwo: '서로 다른 두 장치를 선택하세요.',
  onlyOne: (name) => `${name}만`,

  ongoing: '진행 중',
  recovered: '복구됨',
  noOngoing: '진행 중인 사건이 없습니다.',
  noRecovered: '복구된 사건이 없습니다.',
  incidentsFailed: '사건을 불러오지 못했습니다. 사건이 있는 장치가 아래에 빠져 있을 수 있습니다.',
  incidentsMissing: '이 버전의 허브는 사건을 기록하지 않습니다.',
  incidentsMissingHelp: '보고가 끊긴 장치는 장치 화면에서 볼 수 있습니다.',
  incidentState: { open: '발생', acknowledged: '확인됨', recovered: '복구됨' },
  rule: '규칙',
  since: '시작',
  lasted: '지속 시간',
  period: '기간',
  openGraph: '그래프 보기',
  lastSeen: (when) => `마지막 확인 ${when}`,
  goneDevice: '제거된 장치',

  seconds: (n) => `${n}초`,
  minutes: (n) => `${n}분`,
  hours: (n) => `${n}시간`,
  daysShort: (n) => `${n}일`,
}

export const TEXTS: Record<Lang, Text> = { en, ko }

export function chooseLang(stored: string | null, preferred: readonly string[]): Lang {
  if (stored === 'en' || stored === 'ko') return stored
  const first = preferred.find((l) => /^(en|ko)\b/i.test(l))
  return first?.toLowerCase().startsWith('ko') ? 'ko' : 'en'
}

/** The two largest units of a duration, such as "1 d 3 h". */
export function duration(ms: number, t: Text): string {
  const seconds = Math.max(0, Math.round(ms / 1000))
  if (seconds < 60) return t.seconds(seconds)
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return t.minutes(minutes)
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return [t.hours(hours), minutes % 60 ? t.minutes(minutes % 60) : ''].filter(Boolean).join(' ')
  const days = Math.floor(hours / 24)
  return [t.daysShort(days), days < 10 && hours % 24 ? t.hours(hours % 24) : ''].filter(Boolean).join(' ')
}

export class Format {
  readonly t: Text
  private when: Intl.DateTimeFormat
  private hourOnly: Intl.DateTimeFormat
  private clock: Intl.DateTimeFormat
  private day: Intl.DateTimeFormat
  private numbers: Intl.NumberFormat
  private whole: Intl.NumberFormat

  constructor(lang: Lang) {
    this.t = TEXTS[lang]
    const locale = lang === 'ko' ? 'ko-KR' : 'en-GB'
    const time = { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' } as const
    this.when = new Intl.DateTimeFormat(locale, { month: 'short', day: 'numeric', ...time })
    this.hourOnly = new Intl.DateTimeFormat(locale, time)
    this.clock = new Intl.DateTimeFormat(locale, { ...time, second: '2-digit' })
    this.day = new Intl.DateTimeFormat(locale, { month: 'short', day: 'numeric' })
    this.numbers = new Intl.NumberFormat(locale, { maximumSignificantDigits: 3 })
    this.whole = new Intl.NumberFormat(locale)
  }

  dateTime = (t: number): string => this.when.format(t)
  time = (t: number): string => this.hourOnly.format(t)
  timeWithSeconds = (t: number): string => this.clock.format(t)
  date = (t: number): string => this.day.format(t)
  /** Three significant digits, but never rounds away whole numbers. */
  number = (n: number): string => (Math.abs(n) >= 1000 ? this.whole.format(Math.round(n)) : this.numbers.format(n))
  /** A loss that is not zero must not read as zero. */
  percent = (n: number): string => (n > 0 && n < 0.01 ? '<0.01' : this.numbers.format(n)) + '%'
  duration = (ms: number): string => duration(ms, this.t)
  /** Clocks of browser and hub may differ by some seconds. */
  age = (ms: number): string => (ms < -MINUTE ? this.t.future : this.t.ago(this.duration(ms)))
}

/** The offset instead of the zone name, which would tell where someone is. */
export function zone(at: number): string {
  const minutes = -new Date(at).getTimezoneOffset()
  const pad = (n: number) => String(Math.floor(n)).padStart(2, '0')
  return `UTC${minutes < 0 ? '-' : '+'}${pad(Math.abs(minutes) / 60)}:${pad(Math.abs(minutes) % 60)}`
}
