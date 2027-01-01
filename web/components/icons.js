'use strict';
const icons = {
 calendar:'M5 5h14a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2M3 10h18M8 3v4M16 3v4M8 14h1m3 0h1m3 0h1M8 17h1m3 0h1',
 rows:'M4 5h16M4 12h16M4 19h16',
 exclusions:'M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0 M5.6 5.6l12.8 12.8',
 health:'M3 12h5l3-8 4 16 3-8h3 M4 7V4h3 M17 20h3v-3',
 bell:'M5 10a7 7 0 1 1 14 0v4l2 3H3l2-3z M10 20a2 2 0 0 0 4 0',
 grid:'M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h7v7h-7z',
 review:'M11 20H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v5 M7 9h10 M7 13h4 M19 17a3 3 0 1 1-6 0 3 3 0 1 1 6 0 M19 19l3 3',
 history:'M3 11a9 9 0 1 1 2 7 M3 5v6h6 M12 7v5l4 2',
 settings:'M9 4l1-2h4l1 2 2 1 2-.3 2 3.4-1.4 1.8v4.2l1.4 1.8-2 3.4-2-.3-2 1-1 2h-4l-1-2-2-1-2 .3-2-3.4 1.4-1.8V9.9L3 8.1l2-3.4L7 5z M16 12a4 4 0 1 1-8 0 4 4 0 1 1 8 0',
 desktop:'M3 4h18v13H3zM12 17v4M8 21h8',
 nas:'M3 4h18v7H3zM3 14h18v7H3zM6 7.5h1M6 17.5h1M12 7.5h6M12 17.5h6',
 film:'M3 4h18v16H3zM7 4v16M17 4v16M3 9h4M3 15h4M17 9h4M17 15h4M7 12h10',
 play:'M6 4l13 8-13 8z',pause:'M7 5h3v14H7zM14 5h3v14h-3z',
 scan:'M3 8V4a1 1 0 0 1 1-1h4M16 3h4a1 1 0 0 1 1 1v4M21 16v4a1 1 0 0 1-1 1h-4M8 21H4a1 1 0 0 1-1-1v-4M3 12h18',
 pulse:'M2 12h5l3-9 4 18 3-9h5',speed:'M3 18a10 10 0 1 1 18 0M12 15l5-6M13 15a1 1 0 1 1-2 0 1 1 0 0 1 2 0',
 search:'M18 10.5a7.5 7.5 0 1 1-15 0 7.5 7.5 0 1 1 15 0 M16 16l5 5',
 inbox:'M3 12l4-8h10l4 8v8H3z M3 12h5l2 3h4l2-3h5',
 clock:'M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0 M12 7v5l3 2',
 arrow:'M4 12h16M14 6l6 6-6 6',check:'M4 12l5 5L20 6',x:'M6 6l12 12M18 6L6 18',
 refresh:'M4 11a8 8 0 0 1 14-5l2 3M20 4v5h-5M20 13a8 8 0 0 1-14 5l-2-3M4 20v-5h5',
 terminal:'M3 4h18v16H3zM6 9l3 3-3 3M12 15h5',
 copy:'M9 9h12v12H9zM5 15H3V3h12v2',save:'M4 3h13l4 4v14H3V3h1M8 3v6h8V3M8 21v-8h8v8',
 undo:'M4 4v6h6M4 10l4-4a8 8 0 1 1-1 12',
 link:'M9 15l6-6M8 10l-3 3a4.2 4.2 0 0 0 6 6l3-3M16 14l3-3a4.2 4.2 0 0 0-6-6l-3 3'
};
const iconComponent={props:['name'],setup(props){return ()=>Vue.h('svg',{class:'ico',viewBox:'0 0 24 24',fill:'none',stroke:'currentColor','stroke-width':1.8,'stroke-linecap':'round','stroke-linejoin':'round','aria-hidden':true},[Vue.h('path',{d:icons[props.name]})])}};
