// Atlas 3D Showcase Render Kit (three.js r187).
// Provides HDRI environment loading (RGBELoader + PMREM), 4x MSAA EffectComposer
// with GTAOPass + UnrealBloomPass + OutputPass, soft grounded contact shadows,
// Sketchfab-grade automotive physical materials, and reflective Gerstner water.
import { RGBELoader } from 'three/addons/loaders/RGBELoader.js';
import { EffectComposer } from 'three/addons/postprocessing/EffectComposer.js';
import { RenderPass } from 'three/addons/postprocessing/RenderPass.js';
import { GTAOPass } from 'three/addons/postprocessing/GTAOPass.js';
import { UnrealBloomPass } from 'three/addons/postprocessing/UnrealBloomPass.js';
import { OutputPass } from 'three/addons/postprocessing/OutputPass.js';

export async function loadHDRIEnvironment(THREE, renderer, scene, url, opts = {}) {
  const pmrem = new THREE.PMREMGenerator(renderer);
  pmrem.compileEquirectangularShader();
  try {
    const loader = new RGBELoader();
    const hdrTex = await loader.loadAsync(url);
    const target = pmrem.fromEquirectangular(hdrTex);
    hdrTex.dispose();
    if (scene.environment && scene.environment !== target.texture) {
      scene.environment.dispose();
    }
    scene.environment = target.texture;
    if (opts.background) scene.background = target.texture;
    if (opts.intensity !== undefined) scene.environmentIntensity = opts.intensity;
    return target;
  } finally {
    pmrem.dispose();
  }
}

export function createShowcaseComposer(THREE, renderer, scene, camera, opts = {}) {
  const w = opts.width || window.innerWidth || 1280;
  const h = opts.height || window.innerHeight || 720;
  const samples = opts.samples ?? 4;

  const rt = new THREE.WebGLRenderTarget(w, h, {
    type: THREE.HalfFloatType,
    samples,
  });
  const composer = new EffectComposer(renderer, rt);
  composer.addPass(new RenderPass(scene, camera));

  if (opts.ao !== false) {
    const gtao = new GTAOPass(scene, camera, w, h);
    gtao.output = GTAOPass.OUTPUT.Default;
    gtao.updateGtaoMaterial({
      radius: opts.aoRadius ?? 0.35,
      distanceExponent: 1.5,
      thickness: 1.0,
      scale: opts.aoScale ?? 1.15,
      samples: 16,
      distanceFallOff: 1.0,
    });
    composer.addPass(gtao);
  }

  const bloom = new UnrealBloomPass(
    new THREE.Vector2(w, h),
    opts.bloomStrength ?? 0.18,
    opts.bloomRadius ?? 0.45,
    opts.bloomThreshold ?? 1.05
  );
  composer.addPass(bloom);
  composer.addPass(new OutputPass());

  return {
    composer,
    bloom,
    setSize(nw, nh) {
      composer.setSize(nw, nh);
    },
    render() {
      composer.render();
    },
    dispose() {
      rt.dispose();
      composer.dispose();
    },
  };
}

export function createContactShadowPlane(THREE, width = 5.2, depth = 3.0, opacity = 0.65) {
  const canvas = document.createElement('canvas');
  canvas.width = 512;
  canvas.height = 512;
  const ctx = canvas.getContext('2d');
  const grad = ctx.createRadialGradient(256, 256, 40, 256, 256, 245);
  grad.addColorStop(0.0, `rgba(0,0,0,${opacity})`);
  grad.addColorStop(0.55, `rgba(0,0,0,${opacity * 0.55})`);
  grad.addColorStop(1.0, 'rgba(0,0,0,0)');
  ctx.fillStyle = grad;
  ctx.fillRect(0, 0, 512, 512);

  const tex = new THREE.CanvasTexture(canvas);
  tex.colorSpace = THREE.SRGBColorSpace;
  const mat = new THREE.MeshBasicMaterial({
    map: tex,
    transparent: true,
    depthWrite: false,
  });
  const geo = new THREE.PlaneGeometry(width, depth);
  const mesh = new THREE.Mesh(geo, mat);
  mesh.rotation.x = -Math.PI / 2;
  mesh.position.y = 0.004;
  return mesh;
}

export function createAutomotiveMaterials(THREE, paintHex = 0xc81018) {
  return {
    carPaint: new THREE.MeshPhysicalMaterial({
      color: paintHex,
      metalness: 0.85,
      roughness: 0.16,
      clearcoat: 1.0,
      clearcoatRoughness: 0.03,
      envMapIntensity: 1.35,
    }),
    tintedGlass: new THREE.MeshPhysicalMaterial({
      color: 0x101820,
      metalness: 0.0,
      roughness: 0.04,
      transmission: 0.82,
      ior: 1.52,
      thickness: 0.04,
    }),
    chrome: new THREE.MeshStandardMaterial({
      color: 0xe6ebf2,
      metalness: 0.98,
      roughness: 0.06,
    }),
    satinAlloy: new THREE.MeshStandardMaterial({
      color: 0xc2c8d0,
      metalness: 0.94,
      roughness: 0.22,
    }),
    tireRubber: new THREE.MeshStandardMaterial({
      color: 0x121316,
      metalness: 0.0,
      roughness: 0.82,
    }),
    brakeCaliper: new THREE.MeshPhysicalMaterial({
      color: 0xd10a10,
      metalness: 0.65,
      roughness: 0.24,
      clearcoat: 0.9,
    }),
    carbonFiber: new THREE.MeshPhysicalMaterial({
      color: 0x14161a,
      metalness: 0.25,
      roughness: 0.28,
      clearcoat: 0.8,
      clearcoatRoughness: 0.08,
    }),
  };
}

export function createReflectiveWater(THREE, opts = {}) {
  const size = opts.size || 240;
  const segs = opts.segments || 160;
  const geo = new THREE.PlaneGeometry(size, size, segs, segs);
  geo.rotateX(-Math.PI / 2);

  const mat = new THREE.ShaderMaterial({
    transparent: false,
    uniforms: {
      uTime: { value: 0 },
      uSunDir: { value: new THREE.Vector3(0.45, 0.65, 0.4).normalize() },
      uSunColor: { value: new THREE.Color(0xfff0d4) },
      uSkyColor: { value: new THREE.Color(0x6da6d9) },
      uDeepColor: { value: new THREE.Color(0x062033) },
      uShallowColor: { value: new THREE.Color(0x165b6e) },
    },
    vertexShader: `
      uniform float uTime;
      varying vec3 vWorldPos;
      varying vec3 vNormal;
      void main() {
        vec3 p = position;
        float w1 = sin(p.x * 0.35 + uTime * 1.4) * cos(p.z * 0.25 + uTime * 1.1) * 0.16;
        float w2 = sin(p.x * 0.85 - p.z * 0.65 + uTime * 2.1) * 0.06;
        p.y += w1 + w2;
        float dx = 0.35 * 0.16 * cos(p.x * 0.35 + uTime * 1.4) * cos(p.z * 0.25 + uTime * 1.1)
                 + 0.85 * 0.06 * cos(p.x * 0.85 - p.z * 0.65 + uTime * 2.1);
        float dz = -0.25 * 0.16 * sin(p.x * 0.35 + uTime * 1.4) * sin(p.z * 0.25 + uTime * 1.1)
                 - 0.65 * 0.06 * cos(p.x * 0.85 - p.z * 0.65 + uTime * 2.1);
        vNormal = normalize(vec3(-dx, 1.0, -dz));
        vec4 wp = modelMatrix * vec4(p, 1.0);
        vWorldPos = wp.xyz;
        gl_Position = projectionMatrix * viewMatrix * wp;
      }
    `,
    fragmentShader: `
      uniform vec3 uSunDir;
      uniform vec3 uSunColor;
      uniform vec3 uSkyColor;
      uniform vec3 uDeepColor;
      uniform vec3 uShallowColor;
      varying vec3 vWorldPos;
      varying vec3 vNormal;
      void main() {
        vec3 N = normalize(vNormal);
        vec3 V = normalize(cameraPosition - vWorldPos);
        vec3 L = normalize(uSunDir);
        float fresnel = pow(1.0 - max(dot(N, V), 0.0), 4.0);
        float dist = length(vWorldPos.xz);
        vec3 base = mix(uShallowColor, uDeepColor, clamp(dist / 85.0, 0.0, 1.0));
        vec3 H = normalize(L + V);
        float spec = pow(max(dot(N, H), 0.0), 220.0);
        vec3 col = mix(base, uSkyColor, clamp(fresnel * 0.85 + 0.08, 0.0, 0.95)) + uSunColor * spec * 1.6;
        gl_FragColor = vec4(col, 1.0);
      }
    `,
  });

  const mesh = new THREE.Mesh(geo, mat);
  mesh.userData.update = (t) => { mat.uniforms.uTime.value = t; };
  return mesh;
}
