import bpy, math, sys
bpy.ops.object.select_all(action='SELECT');bpy.ops.object.delete(use_global=False)
def mat(name,color,metal=0):
 m=bpy.data.materials.new(name);m.diffuse_color=(*color,1);m.use_nodes=True;p=m.node_tree.nodes.get('Principled BSDF');p.inputs['Base Color'].default_value=(*color,1);p.inputs['Roughness'].default_value=.79;p.inputs['Metallic'].default_value=metal;return m
wood=mat('Weathered timber',(.27,.12,.047)); iron=mat('Oxidized iron',(.12,.105,.08),.7)
def group(name):
 c=bpy.data.collections.new(name);bpy.context.scene.collection.children.link(c);return c
def move(o,c,m):
 for old in list(o.users_collection):old.objects.unlink(o)
 c.objects.link(o);o.data.materials.append(m)
def box(c,name,loc,scale,m):
 bpy.ops.mesh.primitive_cube_add(size=1,location=loc);o=bpy.context.object;o.name=name;o.scale=scale;bpy.ops.object.transform_apply(location=False,rotation=False,scale=True);move(o,c,m)
def cylinder(c,name,r,depth,z,m,verts=32):
 bpy.ops.mesh.primitive_cylinder_add(vertices=verts,radius=r,depth=depth,location=(0,0,z));o=bpy.context.object;o.name=name;move(o,c,m)
c=group('Crate');box(c,'plank body',(0,0,.36),(.72,.58,.72),wood)
for y in [-.303,.303]:
 for z in [.12,.60]:box(c,'cross rail',(0,y,z),(.78,.035,.075),wood)
 for x in [-.30,.30]:box(c,'corner batten',(x,y,.36),(.065,.035,.72),wood)
c=group('Barrel');cylinder(c,'staves',.34,.80,.41,wood)
for z in [.13,.35,.63,.76]:cylinder(c,'iron hoop',.354,.045,z,iron)
cylinder(c,'lid',.32,.016,.817,wood)
bpy.ops.wm.save_as_mainfile(filepath=sys.argv[sys.argv.index('--')+1])
