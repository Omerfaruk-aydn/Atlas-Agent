"""Apply reusable packed procedural wood and weathered metal image materials.

Usage: blender -b --python atlas_pbr_materials.py -- source.blend output.blend texture-dir
Uses existing UV coordinates. Source is opened but never saved over.
"""
import argparse
import hashlib
import math
from pathlib import Path
import sys

import bpy
import numpy as np


def image(name, pixels, path, color):
    height, width, _ = pixels.shape
    img = bpy.data.images.new(name, width=width, height=height, alpha=True)
    img.colorspace_settings.name = color
    img.pixels.foreach_set(np.asarray(pixels, dtype=np.float32).ravel())
    img.file_format = 'PNG'
    img.filepath_raw = str(path)
    img.save()
    img.pack()
    return img


def rgba(rgb):
    return np.concatenate((np.clip(rgb, 0, 1), np.ones((*rgb.shape[:2], 1))), axis=2)


def normal_from_height(height, strength):
    dx = (np.roll(height, -1, axis=1) - np.roll(height, 1, axis=1)) * strength
    dy = (np.roll(height, -1, axis=0) - np.roll(height, 1, axis=0)) * strength
    normal = np.stack((-dx, -dy, np.ones_like(height)), axis=-1)
    normal /= np.linalg.norm(normal, axis=-1, keepdims=True)
    return normal * 0.5 + 0.5


def material(name, maps, metallic):
    mat = bpy.data.materials.get(name)
    if mat is None:
        raise ValueError(f'Material not found: {name}')
    mat.use_nodes = True
    nodes = mat.node_tree.nodes
    nodes.clear()
    output = nodes.new('ShaderNodeOutputMaterial')
    bsdf = nodes.new('ShaderNodeBsdfPrincipled')
    bsdf.inputs['Metallic'].default_value = metallic
    uv = nodes.new('ShaderNodeTexCoord')
    links = mat.node_tree.links
    links.new(bsdf.outputs['BSDF'], output.inputs['Surface'])
    for label, img in maps.items():
        node = nodes.new('ShaderNodeTexImage')
        node.name = 'Atlas ' + label
        node.image = img
        links.new(uv.outputs['UV'], node.inputs['Vector'])
        if label == 'albedo':
            links.new(node.outputs['Color'], bsdf.inputs['Base Color'])
        elif label == 'roughness':
            links.new(node.outputs['Color'], bsdf.inputs['Roughness'])
        else:
            normal = nodes.new('ShaderNodeNormalMap')
            links.new(node.outputs['Color'], normal.inputs['Color'])
            links.new(normal.outputs['Normal'], bsdf.inputs['Normal'])


def run():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('source')
    parser.add_argument('output')
    parser.add_argument('texture_directory')
    parser.add_argument('--wood-material', action='append', dest='wood_materials')
    parser.add_argument('--metal-material', action='append', dest='metal_materials')
    args = parser.parse_args(sys.argv[sys.argv.index('--') + 1:])
    source, output, directory = map(Path, (args.source, args.output, args.texture_directory))
    wood_materials = args.wood_materials or ['Aged oak', 'Oak end grain']
    metal_materials = args.metal_materials or ['Forged iron', 'Oxidized fasteners']
    source = source.resolve(strict=True)
    output = output.resolve()
    directory = directory.resolve()
    if output.exists() or directory.exists():
        raise FileExistsError('Output blend or texture directory already exists')
    directory.mkdir(parents=True)
    bpy.ops.wm.open_mainfile(filepath=str(source))
    for name in wood_materials + metal_materials:
        if bpy.data.materials.get(name) is None:
            raise ValueError(f'Material not found: {name}')
    for obj in bpy.data.objects:
        if obj.type == 'MESH' and any(slot.material and slot.material.name in wood_materials + metal_materials for slot in obj.material_slots) and not obj.data.uv_layers:
            raise ValueError(f'Mesh has no UV map: {obj.name}')
    size = 512
    y, x = np.mgrid[0:size, 0:size] / size
    rng = np.random.default_rng(2841)
    # Irregular, low-contrast longitudinal grain combines many frequencies.
    warp = .02*np.sin(2*math.pi*y*2) + .008*np.sin(2*math.pi*y*5 + x*4)
    phase = x + warp
    grain = np.zeros_like(x)
    for frequency, amplitude in ((9,.35),(17,.24),(29,.16),(43,.1),(71,.06)):
        grain += amplitude*np.sin(2*math.pi*(phase*frequency + .08*np.sin(y*frequency*.19)))
    speckle = rng.random((size,size))
    pores = (speckle > .982).astype(float)
    scratches = np.exp(-((np.sin(2*math.pi*(x*6 + .013*np.sin(y*8))))/.035)**2) * .12
    fibre = np.clip(.5 + .12*grain - .08*pores - scratches*.08,0,1)
    wood_rgb = np.stack((.14+.22*fibre, .065+.14*fibre, .025+.075*fibre),axis=-1)
    wood_rough = np.clip(.75 + .11*grain + .09*pores + .05*(speckle-.5),.55,.98)
    wood_height = .16*grain - .2*pores - scratches
    metal_noise = rng.random((size,size))
    patina = np.clip(.4 + .16*np.sin(2*math.pi*x*3)*np.sin(2*math.pi*y*4) + .18*(metal_noise-.5),0,1)
    metal_rgb = np.stack((.08+.10*patina, .075+.07*patina, .07+.045*patina),axis=-1)
    metal_rough = np.clip(.38+.48*patina+.1*(metal_noise-.5),.2,.95)
    metal_height = .2*metal_noise + .12*patina
    maps = {}
    for kind, rgb, rough, height in [('wood',wood_rgb,wood_rough,wood_height), ('metal',metal_rgb,metal_rough,metal_height)]:
        maps[kind] = {
            'albedo': image(kind+'_albedo',rgba(rgb),directory/(kind+'_albedo.png'),'sRGB'),
            'roughness': image(kind+'_roughness',rgba(np.repeat(rough[...,None],3,axis=2)),directory/(kind+'_roughness.png'),'Non-Color'),
            'normal': image(kind+'_normal',rgba(normal_from_height(height, 0.16 if kind == 'wood' else 0.12)),directory/(kind+'_normal.png'),'Non-Color'),
        }
    for obj in bpy.data.objects:
        if obj.type == 'MESH' and obj.data.uv_layers.active and any(slot.material and slot.material.name in wood_materials for slot in obj.material_slots):
            obj.data = obj.data.copy()
            digest = hashlib.sha256(obj.name.encode()).digest()
            offset_x, offset_y = digest[0]/255, digest[1]/255
            for uv in obj.data.uv_layers.active.data:
                uv.uv.x += offset_x
                uv.uv.y += offset_y
    for name in wood_materials:
        material(name, maps['wood'], 0)
    for name in metal_materials:
        material(name, maps['metal'], 0.82)
    bpy.ops.wm.save_as_mainfile(filepath=str(output), relative_remap=False)


if __name__ == '__main__':
    run()




