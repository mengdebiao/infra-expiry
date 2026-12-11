<script setup lang="ts">
defineProps<{ name: string; size?: number }>();
const paths: Record<string, string[]> = {
  overview: ['M3 3h7v7H3z', 'M14 3h7v7h-7z', 'M3 14h7v7H3z', 'M14 14h7v7h-7z'],
  domain: [
    'M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0Z',
    'M3 12h18',
    'M12 3a18 18 0 0 1 0 18 18 18 0 0 1 0-18Z',
  ],
  server: [
    'M4 3h16v7H4z',
    'M4 14h16v7H4z',
    'M7 6h.01',
    'M7 17h.01',
    'M12 6h5',
    'M12 17h5',
  ],
  ssl: ['M12 3 3 7v5c0 5 9 9 9 9s9-4 9-9V7l-9-4Z', 'm8 12 3 3 5-6'],
  groups: ['M3 7h7l2 2h9v11H3V7Z', 'M3 7V4h7l2 3'],
  tools: [
    'm14 6 4-4a6 6 0 0 1-7 7L3 17a3 3 0 0 0 4 4l8-8a6 6 0 0 0 7-7l-4 4-4-4Z',
  ],
  activity: ['M3 12h4l3-8 4 16 3-8h4'],
  logs: ['M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8l-6-6Z', 'M14 2v6h6', 'M8 13h8', 'M8 17h8'],
  settings: [
    'M10 2h4l.5 2.8 2.2 1.3 2.7-.9 2 3.5-2.2 1.9v2.8l2.2 1.9-2 3.5-2.7-.9-2.2 1.3L14 22h-4l-.5-2.8-2.2-1.3-2.7.9-2-3.5 2.2-1.9v-2.8L2.6 8.7l2-3.5 2.7.9 2.2-1.3L10 2Z',
    'M15 12a3 3 0 1 1-6 0 3 3 0 0 1 6 0Z',
  ],
  calendar: ['M5 5h14v16H5z', 'M5 10h14', 'M8 3v4', 'M16 3v4', 'm8 15 3 3 5-5'],
  plus: ['M12 5v14', 'M5 12h14'],
  search: ['M18 10a7 7 0 1 1-14 0 7 7 0 0 1 14 0Z', 'm15 15 6 6'],
  refresh: ['M20 8a8 8 0 1 0 0 8', 'M20 3v5h-5'],
  arrow: ['m9 5 7 7-7 7'],
  menu: ['M4 6h16', 'M4 12h16', 'M4 18h16'],
  'sidebar-collapse': ['M4 6h16', 'M10 12h10', 'M4 18h16', 'm6 9-3 3 3 3'],
  'sidebar-expand': ['M4 6h16', 'M4 12h10', 'M4 18h16', 'm18 9 3 3-3 3'],
  close: ['m6 6 12 12', 'M18 6 6 18'],
  sun: ['M16 12a4 4 0 1 1-8 0 4 4 0 0 1 8 0Z', 'M12 2v2', 'M12 20v2', 'M2 12h2', 'M20 12h2', 'm5 5 1.5 1.5', 'm17.5 17.5 1.5 1.5', 'm5 19 1.5-1.5', 'm17.5 6.5 1.5-1.5'],
  moon: ['M20.5 14A8.5 8.5 0 0 1 10 3.5 8.5 8.5 0 1 0 20.5 14Z'],
  monitor: ['M3 4h18v13H3z', 'M12 17v4', 'M8 21h8'],
  logout: ['M10 4H4v16h6', 'M9 12h12', 'm17 8 4 4-4 4'],
  alert: ['m12 3 10 18H2L12 3Z', 'M12 9v5', 'M12 17h.01'],
  check: ['m5 12 4 4L19 6'],
  clock: ['M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0Z', 'M12 6v6l4 2'],
  mail: ['M3 5h18v14H3z', 'm3 5 9 7 9-7'],
  user: ['M16 7a4 4 0 1 1-8 0 4 4 0 0 1 8 0Z', 'M4 21v-2a8 8 0 0 1 16 0v2'],
  github: [
    'M9 19c-4.3 1.3-4.3-2.5-6-3',
    'M15 22v-3.87a3.37 3.37 0 0 0-.94-2.61c3.14-.35 6.44-1.54 6.44-7A5.44 5.44 0 0 0 19 4.77 5.07 5.07 0 0 0 18.91 1S17.73.65 15 2.48a13.38 13.38 0 0 0-7 0C5.27.65 4.09 1 4.09 1A5.07 5.07 0 0 0 4 4.77a5.44 5.44 0 0 0-1.5 3.78c0 5.42 3.3 6.61 6.44 7A3.37 3.37 0 0 0 8 18.13V22',
  ],
};
</script>
<template>
  <svg
    :width="size || 20"
    :height="size || 20"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    stroke-width="1.7"
    stroke-linecap="round"
    stroke-linejoin="round"
    aria-hidden="true"
  >
    <path v-for="(d, i) in paths[name] || paths.calendar" :key="i" :d="d" />
  </svg>
</template>
