"""Build a parametrically scaled, original half-timbered water mill house."""
import argparse, json, math, os, random, sys, tempfile, shutil
from pathlib import Path
import bpy
from mathutils import Vector
p=argparse.ArgumentParser(description=__doc__)
p.add_argument('--output',required=True); p.add_argument('--seed',type=int,default=42); p.add_argument('--scale',type=float,default=1)
a=p.parse_args(sys.argv[sys.argv.index('--')+1:]); target=Path(a.output).resolve()
if target.exists(): raise FileExistsError(target)
if a.scale<=0 or not math.isfinite(a.scale): raise ValueError('scale must be positive')
target.parent.mkdir(parents=True,exist_ok=True); stage=Path(tempfile.mkdtemp(prefix='.mill-',dir=target.parent)); rng=random.Random(a.seed)
try:
 bpy.ops.wm.read_factory_settings(use_empty=True)
 mats={}
 def material(name,color,rough=.8,emission=0):
  m=bpy.data.materials.new(name); m.use_nodes=True; n=m.node_tree.nodes.get('Principled BSDF'); n.inputs['Base Color'].default_value=(*color,1); n.inputs['Roughness'].default_value=rough
  if emission: n.inputs['Emission Color'].default_value=(*color,1); n.inputs['Emission Strength'].default_value=emission
  if not emission:
   nodes=m.node_tree.nodes; links=m.node_tree.links
   for kind in ('albedo','roughness','normal'):
    image=bpy.data.images.new(name+' '+kind,width=64,height=64)
    image.colorspace_settings.name='sRGB' if kind=='albedo' else 'Non-Color'
    pixels=[]
    for yy in range(64):
     for xx in range(64):
      grain=math.sin(xx*.31+math.sin(yy*.09)*2)*.025 + rng.uniform(-.025,.025)
      if kind=='albedo': pixels.extend((max(0,color[0]*(1+grain*2)),max(0,color[1]*(1+grain*2)),max(0,color[2]*(1+grain*2)),1))
      elif kind=='roughness':
       v=max(0,min(1,rough+grain)); pixels.extend((v,v,v,1))
      else: pixels.extend((.5+grain*.15,.5+grain*.1,1,1))
    image.pixels.foreach_set(pixels); image.filepath_raw=str(stage/(name+'-'+kind+'.png')); image.file_format='PNG'; image.save(); image.pack()
    tex=nodes.new('ShaderNodeTexImage'); tex.image=image
    if kind=='albedo': links.new(tex.outputs['Color'],n.inputs['Base Color'])
    elif kind=='roughness': links.new(tex.outputs['Color'],n.inputs['Roughness'])
    else:
     nm=nodes.new('ShaderNodeNormalMap'); links.new(tex.outputs['Color'],nm.inputs['Color']); links.new(nm.outputs['Normal'],n.inputs['Normal'])
  mats[name]=m
 for name,c in [('plaster',(.64,.48,.30)),('oak',(.15,.065,.028)),('stone',(.27,.235,.18)),('stone2',(.36,.31,.24)),('tile',(.31,.09,.045)),('tile2',(.41,.14,.075)),('iron',(.08,.075,.06)),('leaf',(.12,.25,.055)),('flower',(.55,.13,.06)),('glass',(1,.48,.12))]: material(name,c,emission=1.8 if name=='glass' else 0)
 # Separate batches preserve material variety without one draw call per brick.
 batches={name:[[],[],[]] for name in mats}
 def box(name,loc,size,rot=0):
  verts,faces,uvs=batches[name]; base=len(verts); cx,cy,cz=loc; sx,sy,sz=(v/2 for v in size); co=math.cos(rot); si=math.sin(rot)
  for x,y,z in [(-sx,-sy,-sz),(sx,-sy,-sz),(sx,sy,-sz),(-sx,sy,-sz),(-sx,-sy,sz),(sx,-sy,sz),(sx,sy,sz),(-sx,sy,sz)]: verts.append(((cx+x)*a.scale,(cy+y*co-z*si)*a.scale,(cz+y*si+z*co)*a.scale))
  for face in [(0,3,2,1),(4,5,6,7),(0,1,5,4),(1,2,6,5),(2,3,7,6),(3,0,4,7)]: faces.append(tuple(base+j for j in face)); uvs.extend([(0,0),(1,0),(1,1),(0,1)])
 def beam_between(name,p1,p2,width,depth):
  x1,y,z1=p1; x2,_,z2=p2; dx=x2-x1; dz=z2-z1; length=math.hypot(dx,dz); angle=-math.atan2(dx,dz)
  # Construct beam in XZ plane using local mesh vertices.
  verts,faces,uvs=batches[name]; base=len(verts); midx=(x1+x2)/2; midz=(z1+z2)/2; c=math.cos(angle); s=math.sin(angle)
  for x,dy,z in [(-width/2,-depth/2,-length/2),(width/2,-depth/2,-length/2),(width/2,depth/2,-length/2),(-width/2,depth/2,-length/2),(-width/2,-depth/2,length/2),(width/2,-depth/2,length/2),(width/2,depth/2,length/2),(-width/2,depth/2,length/2)]: verts.append(((midx+x*c+z*s)*a.scale,(y+dy)*a.scale,(midz-x*s+z*c)*a.scale))
  for f in [(0,3,2,1),(4,5,6,7),(0,1,5,4),(1,2,6,5),(2,3,7,6),(3,0,4,7)]: faces.append(tuple(base+j for j in f)); uvs.extend([(0,0),(1,0),(1,1),(0,1)])
 # Stone base and plastered jettied upper storey.
 box('stone',(0,0,1.15),(5.3,4.1,2.3)); box('plaster',(0,-.12,3.35),(5.75,4.45,2.1))
 # Individually offset irregular stones on front and side surfaces.
 for row in range(10):
  z=.12+row*.225
  for col in range(12):
   x=-2.45+col*.44+(row%2)*.22
   if x>2.57: continue
   w=rng.uniform(.35,.43); box('stone2' if rng.random()<.4 else 'stone',(x,-2.075-rng.uniform(0,.025),z),(w,.085,rng.uniform(.17,.21)))
  for col in range(9):
   y=-1.85+col*.47+(row%2)*.23
   if y>1.95: continue
   box('stone2' if rng.random()<.4 else 'stone',(-2.68-rng.uniform(0,.025),y,z),(.085,rng.uniform(.38,.46),rng.uniform(.17,.21)))
 # Horizontal rails, vertical posts, and actual diagonal braces on front.
 for z in (2.25,2.38,3.32,4.34): box('oak',(0,-2.38,z),(5.95,.17,.16))
 for x in (-2.78,-1.45,0,1.45,2.78): box('oak',(x,-2.38,3.35),(.15,.17,2.02))
 for x in (-2.15,2.15):
  beam_between('oak',(x-.56,-2.4,2.48),(x+.56,-2.4,4.22),.11,.13); beam_between('oak',(x+.56,-2.4,2.48),(x-.56,-2.4,4.22),.11,.13)
 for x in (-2.4,-1.2,0,1.2,2.4): box('oak',(x,-2.18,2.2),(.16,.52,.22))
 # Broad main roof and individually modeled staggered tiles.
 roof_angle=math.atan2(1.85,2.55); run=2.55; slope=math.hypot(run,1.85)
 for side in (-1,1):
  angle=-side*roof_angle
  box('oak',(0,side*run/2,5.25),(6.25,slope,.14),angle)
  for row in range(13):
   t=(row+.5)/13; y=side*t*run; z=6.18-t*1.85+.07
   for col in range(19):
    x=-2.95+col*.32+(row%2)*.16
    if x>3.1: continue
    box('tile2' if rng.random()<.3 else 'tile',(x,y,z),(.30,slope/13+.065,.055),angle)
 box('tile2',(0,0,6.21),(6.35,.20,.18))
 # Asymmetric lower lean-to and tiled canopy.
 box('oak',(2.95,-.35,1.22),(1.1,3.1,2.44)); box('tile',(2.95,-.35,2.58),(1.3,3.3,.18),.18)
 # Chimney and cap.
 box('stone2',(1.5,.72,5.95),(.58,.62,2.1)); box('stone',(1.5,.72,7.05),(.82,.82,.20))
 # Dormer with small tiled roof.
 box('plaster',(-.6,-1.35,5.25),(1.2,.72,1.1)); box('tile',(-.6,-1.35,5.86),(1.45,1.0,.15),-.18)
 box('oak',(-.6,-1.735,5.25),(.75,.08,.82)); box('glass',(-.6,-1.79,5.25),(.60,.04,.68)); box('oak',(-.6,-1.82,5.25),(.045,.035,.68)); box('oak',(-.6,-1.82,5.25),(.60,.035,.045))
 def window(x,z,w=.75,h=.95):
  y=-2.49; box('oak',(x,y,z),(w+.17,.12,h+.17)); box('glass',(x,y-.075,z),(w,.06,h)); box('oak',(x,y-.115,z),(.055,.055,h)); box('oak',(x,y-.115,z),(w,.055,.055))
  for side in (-1,1):
   box('oak',(x+side*(w/2+.18),y,z),(.22,.12,h));
   for j in range(5): box('stone2',(x+side*(w/2+.18),y-.07,z-.35+j*.17),(.19,.035,.025))
  box('oak',(x,y-.18,z-h/2-.15),(w+.35,.25,.22));
  # Hanging flowers are added as irregular meshes below.
 for x in (-1.6,0,1.6): window(x,3.4,.72,.88)
 for x in (-1.6,.0): window(x,1.48,.7,.9)
 # Detailed door.
 box('oak',(1.55,-2.19,1.00),(1.0,.28,2.0));
 for j in range(5): box('stone2',(1.15+j*.2,-2.35,1),(.025,.04,1.9))
 box('iron',(1.84,-2.39,1),(.08,.08,.08)); box('oak',(1.55,-2.45,2.12),(1.38,.7,.13),-.15)
 # Filled triangular gables under both roof ends.
 for side in (-1,1):
  verts,faces,uvs=batches['plaster']; base=len(verts); x=side*2.66
  verts.extend([(x*a.scale,-2.08*a.scale,4.39*a.scale),(x*a.scale,2.08*a.scale,4.39*a.scale),(x*a.scale,0,6.18*a.scale)])
  faces.append((base,base+1,base+2) if side>0 else (base+2,base+1,base)); uvs.extend([(0,0),(1,0),(.5,1)])
  box('oak',(x,0,4.42),(.14,4.24,.14)); box('oak',(x,0,5.24),(.14,.14,1.7))
 # Exposed side wall timber grid and angled braces.
 for y in (-2.15,-.75,.7,2.05): box('oak',(2.94,y,3.35),(.14,.14,1.9))
 for z in (2.4,3.35,4.3): box('oak',(2.94,0,z),(.14,4.2,.14))
 def side_brace(y1,z1,y2,z2):
  verts,faces,uvs=batches['oak']; base=len(verts); dy=y2-y1; dz=z2-z1; length=math.hypot(dy,dz); wy=.065*dz/length; wz=-.065*dy/length
  for x in (2.87,3.02):
   for y,z in ((y1-wy,z1-wz),(y1+wy,z1+wz),(y2+wy,z2+wz),(y2-wy,z2-wz)): verts.append((x*a.scale,y*a.scale,z*a.scale))
  for face in ((0,1,2,3),(4,7,6,5),(0,4,5,1),(1,5,6,2),(2,6,7,3),(3,7,4,0)): faces.append(tuple(base+i for i in face)); uvs.extend(((0,0),(1,0),(1,1),(0,1)))
 side_brace(-2,2.5,-.85,4.2); side_brace(-.85,2.5,-2,4.2)
 side_brace(.8,2.5,2,4.2); side_brace(2,2.5,.8,4.2)
 # Side window, shutters and iron straps.
 box('oak',(3.03,0,3.36),(.18,.92,1.05)); box('glass',(3.14,0,3.36),(.05,.75,.88)); box('oak',(3.18,0,3.36),(.04,.05,.88)); box('oak',(3.18,0,3.36),(.04,.75,.05))
 for sign in (-1,1): box('oak',(3.08,sign*.6,3.36),(.15,.24,.95))
 # Quoins, threshold, hinges and wall lantern.
 for row in range(9):
  for sign in (-1,1): box('stone2',(sign*2.60,-2.16,.14+row*.24),(.31,.18,.20))
 box('stone2',(1.55,-2.48,.07),(1.24,.58,.14))
 for z in (.38,1.62): box('iron',(1.18,-2.39,z),(.30,.05,.06))
 box('iron',(2.35,-2.40,2.02),(.13,.13,.45)); box('glass',(2.35,-2.42,1.8),(.18,.18,.25)); box('iron',(2.35,-2.42,1.65),(.24,.24,.06))
 # Chimney brickwork and cap, individually staggered.
 for row in range(9):
  for col in range(3):
   x=1.29+col*.2+(row%2)*.08
   box('tile2' if (row+col)%3 else 'stone2',(x,.39,5.0+row*.22),(.18,.055,.18))
 box('iron',(1.5,.72,7.18),(.95,.93,.10)); box('iron',(1.5,.72,7.28),(.68,.65,.12))
 # Round log pile and projecting roof brackets.
 def log(y,z):
  verts,faces,uvs=batches['oak']; base=len(verts); segments=10
  for x in (3.22,3.84):
   for j in range(segments):
    angle=2*math.pi*j/segments; verts.append((x*a.scale,(y+.115*math.cos(angle))*a.scale,(z+.115*math.sin(angle))*a.scale))
  for j in range(segments):
   k=(j+1)%segments; faces.append((base+j,base+k,base+segments+k,base+segments+j)); uvs.extend(((0,0),(1,0),(1,1),(0,1)))
  faces.extend((tuple(base+j for j in reversed(range(segments))),tuple(base+segments+j for j in range(segments)))); uvs.extend([(0,0)]*(segments*2))
 for row in range(3):
  for col in range(4-row): log(-1.1+col*.27+row*.13,.16+row*.20)
 for y in (-1.5,-.45,.6): box('oak',(3.15,y,2.4),(.65,.12,.12),-.2)
 # Leaves and flowers as irregular tapered meshes, replacing cube-only planting.
 def petal(name,center,radius):
  verts,faces,uvs=batches[name]; base=len(verts); x,y,z=center
  verts.extend([((x-radius)*a.scale,y*a.scale,z*a.scale),((x+radius)*a.scale,y*a.scale,z*a.scale),(x*a.scale,(y-radius*.3)*a.scale,(z+radius*1.8)*a.scale),(x*a.scale,(y+radius*.5)*a.scale,(z+radius*.4)*a.scale)])
  for face in ((0,1,2),(0,3,1),(1,3,2),(2,3,0)): faces.append(tuple(base+i for i in face)); uvs.extend(((0,0),(1,0),(.5,1)))
 for center in (-1.6,0,1.6):
  for j in range(14):
   x=center+rng.uniform(-.43,.43); y=-2.75+rng.uniform(-.08,.08); z=2.82-rng.uniform(0,.25)
   petal('leaf',(x,y,z),rng.uniform(.035,.07)); petal('flower',(x+rng.uniform(-.04,.04),y-.025,z+rng.uniform(.02,.14)),rng.uniform(.018,.04))
 # Finish: UV image texture shared by materials, colour remains material specific.
 for name,(verts,faces,uvs) in batches.items():
  if not verts: continue
  mesh=bpy.data.meshes.new(name); mesh.from_pydata(verts,[],faces); mesh.update(); uv=mesh.uv_layers.new(name='UVMap')
  for i,value in enumerate(uvs): uv.data[i].uv=value
  obj=bpy.data.objects.new(name,mesh); bpy.context.scene.collection.objects.link(obj); obj.data.materials.append(mats[name]); bevel=obj.modifiers.new('Soft worn edges','BEVEL'); bevel.width=.012*a.scale; bevel.segments=2
 bpy.ops.wm.save_as_mainfile(filepath=str(stage/'heritage-mill.blend'))
 bpy.ops.object.select_all(action='SELECT'); bpy.ops.export_scene.gltf(filepath=str(stage/'heritage-mill.glb'),export_format='GLB',use_selection=True,export_apply=True)
 manifest={'schema_version':1,'asset_id':'heritage-mill','units':'meters','coordinate_system':'glTF Y-up','source':{'provenance':'generated-original'},'file':'heritage-mill.glb','scale':a.scale,'seed':a.seed,'objects':len(bpy.context.scene.objects)}
 (stage/'manifest.json').write_text(json.dumps(manifest,indent=2)+'\n'); os.rename(stage,target)
finally:
 if stage.exists(): shutil.rmtree(stage)




