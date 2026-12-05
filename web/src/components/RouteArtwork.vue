<template>
  <div class="print-ink" aria-hidden="true">
    <svg class="print-wide" viewBox="0 0 1440 696" preserveAspectRatio="xMidYMid slice" fill="none">
      <defs>
        <pattern id="wide-hatch" width="6" height="6" patternUnits="userSpaceOnUse">
          <circle cx="1" cy="1" r=".85" fill="#10396f" opacity=".29" />
        </pattern>
        <mask id="wide-ribbon">
          <path d="M-135 174H99a118 118 0 0 1 118 118v185a118 118 0 0 0 118 118h877a105 105 0 0 0 105-105V215a118 118 0 0 1 118-118h151" stroke="white" stroke-width="132" />
        </mask>
      </defs>
      <path d="M-132 327H62a57 57 0 0 1 57 57v57a199 199 0 0 0 199 199h185" stroke="#facf4e" stroke-width="60" />
      <path d="M1480 280h-31a48 48 0 0 0-48 48v103" stroke="#f18469" stroke-width="78" />
      <path d="M-135 174H99a118 118 0 0 1 118 118v185a118 118 0 0 0 118 118h877a105 105 0 0 0 105-105V215a118 118 0 0 1 118-118h151" stroke="#2147be" stroke-width="132" />
      <rect width="1440" height="696" fill="url(#wide-hatch)" mask="url(#wide-ribbon)" />
      <path d="M-135 174H99a118 118 0 0 1 118 118v185a118 118 0 0 0 118 118h877a105 105 0 0 0 105-105V215a118 118 0 0 1 118-118h151" stroke="#e2f0f8" stroke-opacity=".86" stroke-width="2" stroke-dasharray="12 12" />
      <path d="M1108 580l16 15-16 15m-23-30 16 15-16 15" stroke="#e2f0f8" stroke-width="3" stroke-linecap="round" stroke-linejoin="round" />
    </svg>
    <svg class="print-narrow" viewBox="0 0 390 480" preserveAspectRatio="xMidYMid slice" fill="none">
      <path d="M-70 390H69a54 54 0 0 0 54-54v-23" stroke="#facf4e" stroke-width="40" />
      <path d="M415 78h-84a49 49 0 0 1-49-49V-13" stroke="#f18469" stroke-width="39" />
      <path d="M-80 87h123a45 45 0 0 0 45-45V34a45 45 0 0 1 45-45h132M-90 434h391a61 61 0 0 0 61-61v-14a48 48 0 0 1 48-48h117" stroke="#2147be" stroke-width="60" />
      <path d="M-80 87h123a45 45 0 0 0 45-45V34a45 45 0 0 1 45-45h132M-90 434h391a61 61 0 0 0 61-61v-14a48 48 0 0 1 48-48h117" stroke="#e2f0f8" stroke-opacity=".86" stroke-width="1.5" stroke-dasharray="8 8" />
      <path d="M249 426l9 8-9 8m-12-16 9 8-9 8" stroke="#e2f0f8" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" />
    </svg>
  </div>
</template>


<style scoped>
.print-ink { position: absolute; inset: 0; z-index: -1; overflow: clip; pointer-events: none; }
.print-ink svg { display: block; width: 100%; height: 100%; }
.print-ink .print-narrow { display: none; }
@media (prefers-reduced-motion: no-preference) {
  .print-ink { animation: route-flow 900ms cubic-bezier(.4, 0, .2, 1); }
}
/* 48 个单位是两种虚线节距（24 和 16）的公倍数，起止图案一致。 */
@keyframes route-flow {
  from { stroke-dashoffset: 48px; }
  to { stroke-dashoffset: 0; }
}
@media (48rem < width <= 67rem) {
  .print-ink .print-wide { width: 125%; max-width: none; margin-left: -12.5%; }
}
@media (width <= 48rem) {
  .print-ink .print-wide { display: none; }
  .print-ink .print-narrow { display: block; }
}
</style>
