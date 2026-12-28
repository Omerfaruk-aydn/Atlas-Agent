"""Build the original water wheel source scene in meters."""
import math
import sys
import bpy
from mathutils import Vector

bpy.ops.wm.read_factory_settings(use_empty=True)
collection = bpy.data.collections.new('WaterWheel')
bpy.context.scene.collection.children.link(collection)

def material(name, color, metallic, roughness):
    mat = bpy.data.materials.new(name)
    mat.diffuse_color = (*color, 1)
    mat.use_nodes = True
    bsdf = mat.node_tree.nodes.get('Principled BSDF')
    bsdf.inputs['Base Color'].default_value = (*color, 1)
    bsdf.inputs['Metallic'].default_value = metallic
    bsdf.inputs['Roughness'].default_value = roughness
    return mat

wood = material('Aged oak', (0.24, 0.105, 0.038), 0, 0.78)
wood_light = material('Oak end grain', (0.36, 0.18, 0.07), 0, 0.72)
metal = material('Forged iron', (0.095, 0.105, 0.11), 0.85, 0.48)
rust = material('Oxidized fasteners', (0.19, 0.095, 0.048), 0.7, 0.66)

def finish(obj, name, mat, bevel=0):
    obj.name = name
    for c in list(obj.users_collection):
        c.objects.unlink(obj)
    collection.objects.link(obj)
    obj.data.materials.append(mat)
    if bevel:
        mod = obj.modifiers.new('Worn edges', 'BEVEL')
        mod.width = bevel
        mod.segments = 2
        obj.modifiers.new('Corner normals', 'WEIGHTED_NORMAL')
    return obj

def box(name, loc, size, mat, angle=0, bevel=0.008):
    bpy.ops.mesh.primitive_cube_add(size=1, location=loc)
    obj = bpy.context.object
    obj.dimensions = size
    bpy.ops.object.transform_apply(location=False, rotation=False, scale=True)
    obj.rotation_euler[1] = angle
    return finish(obj, name, mat, bevel)

def cylinder(name, loc, radius, depth, mat, verts=24):
    bpy.ops.mesh.primitive_cylinder_add(vertices=verts, radius=radius, depth=depth, location=loc, rotation=(math.pi/2, 0, 0))
    return finish(bpy.context.object, name, mat, 0.006)

def torus(name, y, radius, tube, mat):
    bpy.ops.mesh.primitive_torus_add(major_segments=96, minor_segments=12, location=(0,y,0), rotation=(math.pi/2,0,0), major_radius=radius, minor_radius=tube)
    return finish(bpy.context.object, name, mat)

# Wheel centered at origin; axle along Y. Radius including paddle tips is 1.9 m.
for side in (-1, 1):
    y = side * 0.43
    torus('Outer iron tire', y, 1.70, 0.045, metal)
    torus('Inner iron tire', y, 1.48, 0.027, metal)
    cylinder('Hub', (0,y,0), 0.24, 0.20, wood_light, 48)
    cylinder('Hub collar', (0,y + side*0.12,0), 0.18, 0.045, metal, 48)
    for i in range(12):
        a = math.tau*i/12
        box('Oak spoke', (0.83*math.sin(a), y, 0.83*math.cos(a)), (0.12,0.11,1.53), wood_light, a)
        cylinder('Rim rivet', (1.7*math.sin(a),y+side*0.05,1.7*math.cos(a)), 0.026, 0.04, rust, 12)
        cylinder('Hub bolt', (0.14*math.sin(a),y+side*0.15,0.14*math.cos(a)), 0.018, 0.035, rust, 12)
# 24 broad paddles, each with a bracing strip and six visible iron fasteners.
for i in range(24):
    a = math.tau*i/24
    s, c = math.sin(a), math.cos(a)
    box('Paddle oak plank', (1.71*s,0,1.71*c), (0.32,0.94,0.27), wood, a)
    box('Paddle iron strap', (1.81*s,0,1.81*c), (0.035,0.96,0.035), metal, a, 0.004)
    for y in (-0.34,0,0.34):
        cylinder('Paddle rivet', (1.73*s,y,1.73*c), 0.015, 0.045, rust, 12)
cylinder('Axle', (0,0,0), 0.105, 1.38, metal, 48)
for side in (-1,1):
    cylinder('Axle end cap', (0,side*0.71,0), 0.14, 0.06, rust, 32)
path = sys.argv[sys.argv.index('--')+1]
bpy.ops.wm.save_as_mainfile(filepath=path)
