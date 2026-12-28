// Scene-specific camera positions; times are seconds.
export const stationShots = {
  wide: [{ time: 0, position: [11, 5.3, 21], target: [0, 3.0, 0], fov: 43 }],
  detail: [{ time: 0, position: [6, 5.2, 10], target: [0, 4, 0], fov: 40 }],
  motion: [{ time: 0, position: [13, 7, 18], target: [0, 3.4, 0], fov: 42 },
    { time: 8, position: [12, 6, 18.5], target: [0, 4, 0], fov: 47, easing: 'smooth' }],
};
