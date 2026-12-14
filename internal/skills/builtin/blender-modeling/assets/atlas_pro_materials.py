"""ATLAS-AGENT Pro Blender Procedural PBR Material Library (12 Shader Node presets).

All materials are built purely with Blender Shader Nodes (Principled BSDF +
Noise/Voronoi/Wave/AO/Geometry/Bump) so assets render photorealistically in
Cycles/EEVEE and export cleanly to GLB/Three.js without external image files.
"""

import bpy


def _new_node_tree(name):
    """Create or reuse a node-based material and return (mat, nodes, links, bsdf, out)."""
    mat = bpy.data.materials.get(name)
    if mat is None:
        mat = bpy.data.materials.new(name=name)
    mat.use_nodes = True
    nt = mat.node_tree
    nodes = nt.nodes
    links = nt.links
    nodes.clear()

    out = nodes.new("ShaderNodeOutputMaterial")
    out.location = (600, 0)

    bsdf = nodes.new("ShaderNodeBsdfPrincipled")
    bsdf.location = (260, 0)
    links.new(bsdf.outputs["BSDF"], out.inputs["Surface"])
    return mat, nodes, links, bsdf, out


def _set_input(node, names, value):
    """Set the first matching input socket on a shader node (Blender 3/4/5 safe)."""
    if isinstance(names, str):
        names = (names,)
    for sock_name in names:
        sock = node.inputs.get(sock_name)
        if sock is not None:
            sock.default_value = value
            return sock
    return None


def _get_input(node, names):
    """Return the first matching input socket on a shader node."""
    if isinstance(names, str):
        names = (names,)
    for sock_name in names:
        sock = node.inputs.get(sock_name)
        if sock is not None:
            return sock
    return None


def _add_tex_coord(nodes, links, use_uv=False, loc=(-900, 0)):
    """Add TextureCoordinate + Mapping nodes and return mapping node."""
    tc = nodes.new("ShaderNodeTexCoord")
    tc.location = (loc[0] - 200, loc[1])
    mp = nodes.new("ShaderNodeMapping")
    mp.location = loc
    src = tc.outputs["UV"] if use_uv else tc.outputs["Object"]
    links.new(src, mp.inputs["Vector"])
    return mp


def _add_mix_color(nodes, links, factor, color_a, color_b, loc=(0, 200)):
    """Create a color mix node compatible with Blender 3.x (MixRGB) and 4.x+ (Mix)."""
    try:
        mix = nodes.new("ShaderNodeMix")
        mix.data_type = "RGBA"
        mix.location = loc
        mix.inputs[0].default_value = factor if isinstance(factor, (int, float)) else 0.5
        mix.inputs[6].default_value = color_a
        mix.inputs[7].default_value = color_b
        if not isinstance(factor, (int, float)):
            links.new(factor, mix.inputs[0])
        return mix, mix.outputs[2]
    except Exception:
        mix = nodes.new("ShaderNodeMixRGB")
        mix.location = loc
        mix.inputs["Fac"].default_value = factor if isinstance(factor, (int, float)) else 0.5
        mix.inputs["Color1"].default_value = color_a
        mix.inputs["Color2"].default_value = color_b
        if not isinstance(factor, (int, float)):
            links.new(factor, mix.inputs["Fac"])
        return mix, mix.outputs["Color"]


def _add_bump(nodes, links, height_socket, strength=0.1, distance=0.005, loc=(40, -240)):
    """Add a Bump node wired into BSDF Normal."""
    bump = nodes.new("ShaderNodeBump")
    bump.location = loc
    bump.inputs["Strength"].default_value = strength
    bump.inputs["Distance"].default_value = distance
    if height_socket is not None:
        links.new(height_socket, bump.inputs["Height"])
    return bump


def mat_weathered_metal(
    name="WeatheredMetal",
    base_color=(0.24, 0.26, 0.29, 1.0),
    edge_color=(0.68, 0.70, 0.74, 1.0),
    roughness=0.42,
    wear=0.45,
):
    """Procedural weathered metal with Pointiness edge wear and micro-scratches."""
    mat, nodes, links, bsdf, _ = _new_node_tree(name)
    mp = _add_tex_coord(nodes, links)

    geom = nodes.new("ShaderNodeNewGeometry")
    geom.location = (-700, 320)

    ramp = nodes.new("ShaderNodeValToRGB")
    ramp.location = (-440, 320)
    ramp.color_ramp.elements[0].position = max(0.05, 0.52 - wear * 0.15)
    ramp.color_ramp.elements[1].position = min(0.95, 0.56 + (1.0 - wear) * 0.12)
    links.new(geom.outputs["Pointiness"], ramp.inputs["Fac"])

    noise = nodes.new("ShaderNodeTexNoise")
    noise.location = (-680, 40)
    noise.inputs["Scale"].default_value = 45.0
    noise.inputs["Detail"].default_value = 10.0
    noise.inputs["Roughness"].default_value = 0.65
    links.new(mp.outputs["Vector"], noise.inputs["Vector"])

    _, col_out = _add_mix_color(nodes, links, ramp.outputs["Color"], base_color, edge_color, loc=(-120, 240))
    links.new(col_out, bsdf.inputs["Base Color"])

    rough_map = nodes.new("ShaderNodeMapRange")
    rough_map.location = (-120, 0)
    rough_map.inputs["From Min"].default_value = 0.2
    rough_map.inputs["From Max"].default_value = 0.8
    rough_map.inputs["To Min"].default_value = max(0.12, roughness - 0.18)
    rough_map.inputs["To Max"].default_value = min(0.85, roughness + 0.18)
    links.new(noise.outputs["Fac"], rough_map.inputs["Value"])
    links.new(rough_map.outputs["Result"], bsdf.inputs["Roughness"])

    _set_input(bsdf, ("Metallic",), 0.92)
    bump = _add_bump(nodes, links, noise.outputs["Fac"], strength=0.06, distance=0.002)
    links.new(bump.outputs["Normal"], bsdf.inputs["Normal"])
    return mat


def mat_car_paint_flake(
    name="CarPaintFlake",
    base_color=(0.76, 0.03, 0.05, 1.0),
    flake_scale=320.0,
    metallic=0.72,
    roughness=0.18,
    coat_weight=1.0,
):
    """Automotive metallic flake paint with high-gloss clearcoat."""
    mat, nodes, links, bsdf, _ = _new_node_tree(name)
    mp = _add_tex_coord(nodes, links)

    vor = nodes.new("ShaderNodeTexVoronoi")
    vor.location = (-650, -60)
    vor.inputs["Scale"].default_value = flake_scale
    links.new(mp.outputs["Vector"], vor.inputs["Vector"])

    flake_color = (
        min(1.0, base_color[0] * 1.25 + 0.08),
        min(1.0, base_color[1] * 1.25 + 0.08),
        min(1.0, base_color[2] * 1.25 + 0.08),
        1.0,
    )
    _, col_out = _add_mix_color(nodes, links, 0.18, base_color, flake_color, loc=(-160, 180))
    links.new(col_out, bsdf.inputs["Base Color"])

    rough_map = nodes.new("ShaderNodeMapRange")
    rough_map.location = (-160, -40)
    rough_map.inputs["To Min"].default_value = max(0.06, roughness - 0.05)
    rough_map.inputs["To Max"].default_value = min(0.45, roughness + 0.07)
    links.new(vor.outputs["Distance"], rough_map.inputs["Value"])
    links.new(rough_map.outputs["Result"], bsdf.inputs["Roughness"])

    _set_input(bsdf, ("Metallic",), metallic)
    _set_input(bsdf, ("Coat Weight", "Clearcoat"), coat_weight)
    _set_input(bsdf, ("Coat Roughness", "Clearcoat Roughness"), 0.025)
    _set_input(bsdf, ("Specular IOR Level", "Specular"), 0.6)

    bump = _add_bump(nodes, links, vor.outputs["Distance"], strength=0.015, distance=0.0005)
    links.new(bump.outputs["Normal"], bsdf.inputs["Normal"])
    return mat


def mat_stitched_leather(
    name="StitchedLeather",
    base_color=(0.05, 0.05, 0.055, 1.0),
    roughness=0.50,
    grain_scale=95.0,
    bump_strength=0.14,
):
    """Pebbled automotive/furniture leather with Voronoi cell grain."""
    mat, nodes, links, bsdf, _ = _new_node_tree(name)
    mp = _add_tex_coord(nodes, links)

    vor = nodes.new("ShaderNodeTexVoronoi")
    vor.location = (-660, 0)
    vor.feature = "F1"
    vor.inputs["Scale"].default_value = grain_scale
    links.new(mp.outputs["Vector"], vor.inputs["Vector"])

    noise = nodes.new("ShaderNodeTexNoise")
    noise.location = (-660, 220)
    noise.inputs["Scale"].default_value = 12.0
    noise.inputs["Detail"].default_value = 6.0
    links.new(mp.outputs["Vector"], noise.inputs["Vector"])

    dark = (base_color[0] * 0.72, base_color[1] * 0.72, base_color[2] * 0.72, 1.0)
    _, col_out = _add_mix_color(nodes, links, noise.outputs["Fac"], dark, base_color, loc=(-140, 200))
    links.new(col_out, bsdf.inputs["Base Color"])

    rough_map = nodes.new("ShaderNodeMapRange")
    rough_map.location = (-140, -20)
    rough_map.inputs["To Min"].default_value = max(0.25, roughness - 0.12)
    rough_map.inputs["To Max"].default_value = min(0.85, roughness + 0.12)
    links.new(vor.outputs["Distance"], rough_map.inputs["Value"])
    links.new(rough_map.outputs["Result"], bsdf.inputs["Roughness"])

    _set_input(bsdf, ("Coat Weight", "Clearcoat"), 0.15)
    _set_input(bsdf, ("Coat Roughness", "Clearcoat Roughness"), 0.35)
    bump = _add_bump(nodes, links, vor.outputs["Distance"], strength=bump_strength, distance=0.002)
    links.new(bump.outputs["Normal"], bsdf.inputs["Normal"])
    return mat


def mat_wet_asphalt(
    name="WetAsphalt",
    base_color=(0.045, 0.047, 0.052, 1.0),
    puddle_amount=0.42,
    scale=18.0,
):
    """Wet road asphalt with rough aggregate and mirror-smooth rain puddles."""
    mat, nodes, links, bsdf, _ = _new_node_tree(name)
    mp = _add_tex_coord(nodes, links)

    puddle_noise = nodes.new("ShaderNodeTexNoise")
    puddle_noise.location = (-700, 180)
    puddle_noise.inputs["Scale"].default_value = scale * 0.18
    puddle_noise.inputs["Detail"].default_value = 5.0
    links.new(mp.outputs["Vector"], puddle_noise.inputs["Vector"])

    grit_noise = nodes.new("ShaderNodeTexNoise")
    grit_noise.location = (-700, -100)
    grit_noise.inputs["Scale"].default_value = scale * 14.0
    grit_noise.inputs["Detail"].default_value = 12.0
    links.new(mp.outputs["Vector"], grit_noise.inputs["Vector"])

    puddle_ramp = nodes.new("ShaderNodeValToRGB")
    puddle_ramp.location = (-400, 160)
    puddle_ramp.color_ramp.elements[0].position = max(0.1, 0.52 - puddle_amount * 0.2)
    puddle_ramp.color_ramp.elements[1].position = min(0.9, 0.62 - puddle_amount * 0.15)
    puddle_ramp.color_ramp.elements[0].color = (0.04, 0.04, 0.04, 1.0)
    puddle_ramp.color_ramp.elements[1].color = (0.86, 0.86, 0.86, 1.0)
    links.new(puddle_noise.outputs["Fac"], puddle_ramp.inputs["Fac"])

    wet_color = (base_color[0] * 0.55, base_color[1] * 0.55, base_color[2] * 0.55, 1.0)
    _, col_out = _add_mix_color(nodes, links, puddle_ramp.outputs["Color"], wet_color, base_color, loc=(-100, 220))
    links.new(col_out, bsdf.inputs["Base Color"])
    links.new(puddle_ramp.outputs["Color"], bsdf.inputs["Roughness"])

    math_mul = nodes.new("ShaderNodeMath")
    math_mul.operation = "MULTIPLY"
    math_mul.location = (-200, -180)
    links.new(grit_noise.outputs["Fac"], math_mul.inputs[0])
    links.new(puddle_ramp.outputs["Color"], math_mul.inputs[1])

    bump = _add_bump(nodes, links, math_mul.outputs["Value"], strength=0.22, distance=0.004)
    links.new(bump.outputs["Normal"], bsdf.inputs["Normal"])
    return mat


def mat_aged_limestone(
    name="AgedLimestone",
    base_color=(0.72, 0.67, 0.56, 1.0),
    moss_color=(0.18, 0.25, 0.12, 1.0),
    scale=12.0,
):
    """Architectural limestone with AO crevice darkening and mossy weathering."""
    mat, nodes, links, bsdf, _ = _new_node_tree(name)
    mp = _add_tex_coord(nodes, links)

    ao = nodes.new("ShaderNodeAmbientOcclusion")
    ao.location = (-650, 260)
    ao.inputs["Distance"].default_value = 0.4

    noise = nodes.new("ShaderNodeTexNoise")
    noise.location = (-650, 0)
    noise.inputs["Scale"].default_value = scale
    noise.inputs["Detail"].default_value = 10.0
    noise.inputs["Roughness"].default_value = 0.7
    links.new(mp.outputs["Vector"], noise.inputs["Vector"])

    ramp = nodes.new("ShaderNodeValToRGB")
    ramp.location = (-380, 200)
    ramp.color_ramp.elements[0].position = 0.35
    ramp.color_ramp.elements[1].position = 0.72
    links.new(ao.outputs["AO"], ramp.inputs["Fac"])

    _, col_out = _add_mix_color(nodes, links, ramp.outputs["Color"], moss_color, base_color, loc=(-120, 200))
    links.new(col_out, bsdf.inputs["Base Color"])
    _set_input(bsdf, ("Roughness",), 0.78)

    bump = _add_bump(nodes, links, noise.outputs["Fac"], strength=0.18, distance=0.006)
    links.new(bump.outputs["Normal"], bsdf.inputs["Normal"])
    return mat


def mat_concrete_weathered(
    name="ConcreteWeathered",
    base_color=(0.45, 0.44, 0.42, 1.0),
    roughness=0.82,
    scale=10.0,
):
    """Architectural poured concrete with subtle mottling and surface pitting."""
    mat, nodes, links, bsdf, _ = _new_node_tree(name)
    mp = _add_tex_coord(nodes, links)

    noise_macro = nodes.new("ShaderNodeTexNoise")
    noise_macro.location = (-660, 160)
    noise_macro.inputs["Scale"].default_value = scale * 0.4
    noise_macro.inputs["Detail"].default_value = 8.0
    links.new(mp.outputs["Vector"], noise_macro.inputs["Vector"])

    noise_micro = nodes.new("ShaderNodeTexNoise")
    noise_micro.location = (-660, -80)
    noise_micro.inputs["Scale"].default_value = scale * 6.0
    noise_micro.inputs["Detail"].default_value = 12.0
    links.new(mp.outputs["Vector"], noise_micro.inputs["Vector"])

    dark = (base_color[0] * 0.78, base_color[1] * 0.78, base_color[2] * 0.78, 1.0)
    _, col_out = _add_mix_color(nodes, links, noise_macro.outputs["Fac"], dark, base_color, loc=(-140, 180))
    links.new(col_out, bsdf.inputs["Base Color"])

    rough_map = nodes.new("ShaderNodeMapRange")
    rough_map.location = (-140, -20)
    rough_map.inputs["To Min"].default_value = max(0.45, roughness - 0.14)
    rough_map.inputs["To Max"].default_value = min(0.98, roughness + 0.12)
    links.new(noise_macro.outputs["Fac"], rough_map.inputs["Value"])
    links.new(rough_map.outputs["Result"], bsdf.inputs["Roughness"])

    bump = _add_bump(nodes, links, noise_micro.outputs["Fac"], strength=0.15, distance=0.004)
    links.new(bump.outputs["Normal"], bsdf.inputs["Normal"])
    return mat


def mat_wood_grain(
    name="WoodGrain",
    dark_color=(0.15, 0.075, 0.035, 1.0),
    light_color=(0.40, 0.22, 0.10, 1.0),
    roughness=0.44,
    scale=8.0,
):
    """Procedural anisotropic wood grain using distorted Wave + Noise textures."""
    mat, nodes, links, bsdf, _ = _new_node_tree(name)
    mp = _add_tex_coord(nodes, links)
    mp.inputs["Scale"].default_value = (1.0, 1.0, 6.0)

    wave = nodes.new("ShaderNodeTexWave")
    wave.location = (-640, 140)
    wave.wave_type = "RINGS"
    wave.inputs["Scale"].default_value = scale
    wave.inputs["Distortion"].default_value = 6.5
    wave.inputs["Detail"].default_value = 8.0
    links.new(mp.outputs["Vector"], wave.inputs["Vector"])

    _, col_out = _add_mix_color(nodes, links, wave.outputs["Fac"], dark_color, light_color, loc=(-160, 180))
    links.new(col_out, bsdf.inputs["Base Color"])

    rough_map = nodes.new("ShaderNodeMapRange")
    rough_map.location = (-160, -20)
    rough_map.inputs["To Min"].default_value = max(0.18, roughness - 0.12)
    rough_map.inputs["To Max"].default_value = min(0.85, roughness + 0.14)
    links.new(wave.outputs["Fac"], rough_map.inputs["Value"])
    links.new(rough_map.outputs["Result"], bsdf.inputs["Roughness"])

    bump = _add_bump(nodes, links, wave.outputs["Fac"], strength=0.08, distance=0.002)
    links.new(bump.outputs["Normal"], bsdf.inputs["Normal"])
    return mat


def mat_fabric_weave(
    name="FabricWeave",
    base_color=(0.16, 0.18, 0.22, 1.0),
    roughness=0.88,
    weave_scale=140.0,
):
    """Woven cloth shader with micro-checkered warp/weft pattern and sheen."""
    mat, nodes, links, bsdf, _ = _new_node_tree(name)
    mp = _add_tex_coord(nodes, links, use_uv=True)

    checker = nodes.new("ShaderNodeTexChecker")
    checker.location = (-640, 60)
    checker.inputs["Scale"].default_value = weave_scale
    checker.inputs["Color1"].default_value = base_color
    checker.inputs["Color2"].default_value = (
        base_color[0] * 0.78,
        base_color[1] * 0.78,
        base_color[2] * 0.78,
        1.0,
    )
    links.new(mp.outputs["Vector"], checker.inputs["Vector"])
    links.new(checker.outputs["Color"], bsdf.inputs["Base Color"])

    _set_input(bsdf, ("Roughness",), roughness)
    _set_input(bsdf, ("Sheen Weight", "Sheen"), 0.55)
    _set_input(bsdf, ("Sheen Roughness",), 0.45)

    bump = _add_bump(nodes, links, checker.outputs["Fac"], strength=0.12, distance=0.001)
    links.new(bump.outputs["Normal"], bsdf.inputs["Normal"])
    return mat


def mat_brushed_anodized(
    name="BrushedAnodized",
    base_color=(0.18, 0.19, 0.22, 1.0),
    metallic=0.92,
    roughness=0.26,
    brush_scale=120.0,
):
    """Directional brushed anodized aluminum for interiors, trim, and mecha."""
    mat, nodes, links, bsdf, _ = _new_node_tree(name)
    mp = _add_tex_coord(nodes, links)
    mp.inputs["Scale"].default_value = (1.0, 28.0, 1.0)

    noise = nodes.new("ShaderNodeTexNoise")
    noise.location = (-640, 40)
    noise.inputs["Scale"].default_value = brush_scale
    noise.inputs["Detail"].default_value = 8.0
    links.new(mp.outputs["Vector"], noise.inputs["Vector"])

    _set_input(bsdf, ("Base Color",), base_color)
    _set_input(bsdf, ("Metallic",), metallic)
    _set_input(bsdf, ("Anisotropic",), 0.65)

    rough_map = nodes.new("ShaderNodeMapRange")
    rough_map.location = (-160, 0)
    rough_map.inputs["To Min"].default_value = max(0.10, roughness - 0.08)
    rough_map.inputs["To Max"].default_value = min(0.55, roughness + 0.08)
    links.new(noise.outputs["Fac"], rough_map.inputs["Value"])
    links.new(rough_map.outputs["Result"], bsdf.inputs["Roughness"])

    bump = _add_bump(nodes, links, noise.outputs["Fac"], strength=0.04, distance=0.001)
    links.new(bump.outputs["Normal"], bsdf.inputs["Normal"])
    return mat


def mat_frosted_acrylic(
    name="FrostedAcrylic",
    base_color=(0.88, 0.92, 0.96, 1.0),
    roughness=0.28,
    transmission=0.85,
    ior=1.49,
):
    """Frosted translucent acrylic/polycarbonate for headlight diffusers & signage."""
    mat, nodes, links, bsdf, _ = _new_node_tree(name)
    mp = _add_tex_coord(nodes, links)

    noise = nodes.new("ShaderNodeTexNoise")
    noise.location = (-620, 0)
    noise.inputs["Scale"].default_value = 180.0
    noise.inputs["Detail"].default_value = 6.0
    links.new(mp.outputs["Vector"], noise.inputs["Vector"])

    _set_input(bsdf, ("Base Color",), base_color)
    _set_input(bsdf, ("Roughness",), roughness)
    _set_input(bsdf, ("Transmission Weight", "Transmission"), transmission)
    _set_input(bsdf, ("IOR",), ior)

    bump = _add_bump(nodes, links, noise.outputs["Fac"], strength=0.03, distance=0.001)
    links.new(bump.outputs["Normal"], bsdf.inputs["Normal"])
    return mat


def mat_emissive_glass(
    name="EmissiveGlass",
    base_color=(0.95, 0.98, 1.0, 1.0),
    emission_color=(1.0, 0.96, 0.88, 1.0),
    emission_strength=12.0,
    roughness=0.06,
):
    """LED DRL / neon / taillight glowing optical glass."""
    mat, _, _, bsdf, _ = _new_node_tree(name)
    _set_input(bsdf, ("Base Color",), base_color)
    _set_input(bsdf, ("Roughness",), roughness)
    _set_input(bsdf, ("Transmission Weight", "Transmission"), 0.45)
    _set_input(bsdf, ("IOR",), 1.52)
    _set_input(bsdf, ("Emission Color", "Emission"), emission_color)
    _set_input(bsdf, ("Emission Strength",), emission_strength)
    return mat


def mat_water_clear(
    name="WaterClear",
    tint=(0.72, 0.88, 0.92, 1.0),
    ripple_scale=24.0,
    ripple_strength=0.06,
    ior=1.333,
):
    """Refractive clear water with dual-frequency surface ripples."""
    mat, nodes, links, bsdf, _ = _new_node_tree(name)
    mp = _add_tex_coord(nodes, links)

    noise = nodes.new("ShaderNodeTexNoise")
    noise.location = (-620, 0)
    noise.inputs["Scale"].default_value = ripple_scale
    noise.inputs["Detail"].default_value = 5.0
    noise.inputs["Roughness"].default_value = 0.45
    links.new(mp.outputs["Vector"], noise.inputs["Vector"])

    _set_input(bsdf, ("Base Color",), tint)
    _set_input(bsdf, ("Roughness",), 0.02)
    _set_input(bsdf, ("Transmission Weight", "Transmission"), 0.98)
    _set_input(bsdf, ("IOR",), ior)

    bump = _add_bump(nodes, links, noise.outputs["Fac"], strength=ripple_strength, distance=0.008)
    links.new(bump.outputs["Normal"], bsdf.inputs["Normal"])
    return mat
