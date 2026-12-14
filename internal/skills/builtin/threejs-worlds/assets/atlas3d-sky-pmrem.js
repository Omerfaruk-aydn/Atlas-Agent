// Atlas 3D Physical Sky PMREM Baker (three.js r187).
// Replaces indoor RoomEnvironment on outdoor scenes with a physical sky dome
// baked via PMREMGenerator.fromScene() so metals, glass, and water reflect
// true sky gradients and solar warmth instead of a grey studio box.
export function createSkyPMREM(THREE, renderer) {
  const pmrem = new THREE.PMREMGenerator(renderer);
  pmrem.compileEquirectangularShader();

  const envScene = new THREE.Scene();
  const skyGeo = new THREE.SphereGeometry(50, 32, 20);
  const skyMat = new THREE.ShaderMaterial({
    side: THREE.BackSide,
    depthWrite: false,
    uniforms: {
      uTopColor: { value: new THREE.Color(0x1b4d89) },
      uHorizonColor: { value: new THREE.Color(0xc5ddef) },
      uGroundColor: { value: new THREE.Color(0x28303a) },
      uSunColor: { value: new THREE.Color(0xfff1d6) },
      uSunDir: { value: new THREE.Vector3(0.4, 0.7, 0.4).normalize() },
    },
    vertexShader: `
      varying vec3 vDir;
      void main() {
        vDir = normalize(position);
        gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
      }
    `,
    fragmentShader: `
      uniform vec3 uTopColor;
      uniform vec3 uHorizonColor;
      uniform vec3 uGroundColor;
      uniform vec3 uSunColor;
      uniform vec3 uSunDir;
      varying vec3 vDir;
      void main() {
        vec3 d = normalize(vDir);
        float h = d.y;
        vec3 col = h >= 0.0
          ? mix(uHorizonColor, uTopColor, pow(clamp(h, 0.0, 1.0), 0.55))
          : mix(uHorizonColor * 0.55, uGroundColor, pow(clamp(-h, 0.0, 1.0), 0.6));
        float sunAmt = max(dot(d, normalize(uSunDir)), 0.0);
        col += uSunColor * (pow(sunAmt, 16.0) * 0.45 + pow(sunAmt, 256.0) * 2.5);
        gl_FragColor = vec4(col, 1.0);
      }
    `,
  });
  envScene.add(new THREE.Mesh(skyGeo, skyMat));

  let currentTarget = null;

  return {
    update(opts = {}) {
      if (opts.topColor) skyMat.uniforms.uTopColor.value.set(opts.topColor);
      if (opts.horizonColor) skyMat.uniforms.uHorizonColor.value.set(opts.horizonColor);
      if (opts.groundColor) skyMat.uniforms.uGroundColor.value.set(opts.groundColor);
      if (opts.sunColor) skyMat.uniforms.uSunColor.value.set(opts.sunColor);
      if (opts.sunDir) skyMat.uniforms.uSunDir.value.copy(opts.sunDir).normalize();

      const nextTarget = pmrem.fromScene(envScene, 0.04);
      if (currentTarget) currentTarget.dispose();
      currentTarget = nextTarget;
      return currentTarget.texture;
    },
    dispose() {
      if (currentTarget) currentTarget.dispose();
      skyGeo.dispose();
      skyMat.dispose();
      pmrem.dispose();
    },
  };
}
