export namespace main {
	
	export class CacheInfo {
	    dir: string;
	    enabled: boolean;
	    usedBytes: number;
	    freeBytes: number;
	    freeKnown: boolean;
	
	    static createFrom(source: any = {}) {
	        return new CacheInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.dir = source["dir"];
	        this.enabled = source["enabled"];
	        this.usedBytes = source["usedBytes"];
	        this.freeBytes = source["freeBytes"];
	        this.freeKnown = source["freeKnown"];
	    }
	}
	export class PreviewResult {
	    url: string;
	    bandsUrl: string;
	    bands: number;
	    frames: number;
	    hopSec: number;
	    offsetDb: number;
	
	    static createFrom(source: any = {}) {
	        return new PreviewResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.url = source["url"];
	        this.bandsUrl = source["bandsUrl"];
	        this.bands = source["bands"];
	        this.frames = source["frames"];
	        this.hopSec = source["hopSec"];
	        this.offsetDb = source["offsetDb"];
	    }
	}
	export class SourceInfo {
	    id: string;
	    path: string;
	    name: string;
	    durationSec: number;
	    sampleRate: number;
	    channels: number;
	
	    static createFrom(source: any = {}) {
	        return new SourceInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.path = source["path"];
	        this.name = source["name"];
	        this.durationSec = source["durationSec"];
	        this.sampleRate = source["sampleRate"];
	        this.channels = source["channels"];
	    }
	}
	export class SubAlignResult {
	    project: project.Project;
	    timing: venue.SubTiming;
	
	    static createFrom(source: any = {}) {
	        return new SubAlignResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.project = this.convertValues(source["project"], project.Project);
	        this.timing = this.convertValues(source["timing"], venue.SubTiming);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class WindowResult {
	    url: string;
	    startSec: number;
	    totalSec: number;
	
	    static createFrom(source: any = {}) {
	        return new WindowResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.url = source["url"];
	        this.startSec = source["startSec"];
	        this.totalSec = source["totalSec"];
	    }
	}

}

export namespace params {
	
	export class ParamSpec {
	    path: string;
	    label: string;
	    group: string;
	    kind: string;
	    unit: string;
	    min: number;
	    max: number;
	    step: number;
	    default: number;
	    scale: string;
	    options: string[];
	    advanced: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ParamSpec(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.label = source["label"];
	        this.group = source["group"];
	        this.kind = source["kind"];
	        this.unit = source["unit"];
	        this.min = source["min"];
	        this.max = source["max"];
	        this.step = source["step"];
	        this.default = source["default"];
	        this.scale = source["scale"];
	        this.options = source["options"];
	        this.advanced = source["advanced"];
	    }
	}

}

export namespace project {
	
	export class Fill {
	    id: string;
	    kind: string;
	    x: number;
	    y: number;
	    z: number;
	    aimYawDeg?: number;
	    aimTiltDeg?: number;
	    input: string;
	    gainDb: number;
	    delayMs: number;
	    lowCutHz: number;
	    horizDeg: number;
	    vertDeg: number;
	    muted?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Fill(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.kind = source["kind"];
	        this.x = source["x"];
	        this.y = source["y"];
	        this.z = source["z"];
	        this.aimYawDeg = source["aimYawDeg"];
	        this.aimTiltDeg = source["aimTiltDeg"];
	        this.input = source["input"];
	        this.gainDb = source["gainDb"];
	        this.delayMs = source["delayMs"];
	        this.lowCutHz = source["lowCutHz"];
	        this.horizDeg = source["horizDeg"];
	        this.vertDeg = source["vertDeg"];
	        this.muted = source["muted"];
	    }
	}
	export class Listener {
	    x: number;
	    y: number;
	    z: number;
	    yawDeg: number;
	
	    static createFrom(source: any = {}) {
	        return new Listener(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.x = source["x"];
	        this.y = source["y"];
	        this.z = source["z"];
	        this.yawDeg = source["yawDeg"];
	    }
	}
	export class Output {
	    sampleRate: number;
	    bitDepth: number;
	    targetLufs: number;
	    ceilingDbTp: number;
	
	    static createFrom(source: any = {}) {
	        return new Output(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.sampleRate = source["sampleRate"];
	        this.bitDepth = source["bitDepth"];
	        this.targetLufs = source["targetLufs"];
	        this.ceilingDbTp = source["ceilingDbTp"];
	    }
	}
	export class PA {
	    autoLevel: string;
	    inputLufs: number;
	    lowCutHz: number;
	    lowShelfHz: number;
	    lowShelfDb: number;
	    presenceHz: number;
	    presenceDb: number;
	    presenceQ: number;
	    highShelfHz: number;
	    highShelfDb: number;
	    compThresholdDb: number;
	    compRatio: number;
	    compAttackMs: number;
	    compReleaseMs: number;
	    drive: number;
	
	    static createFrom(source: any = {}) {
	        return new PA(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.autoLevel = source["autoLevel"];
	        this.inputLufs = source["inputLufs"];
	        this.lowCutHz = source["lowCutHz"];
	        this.lowShelfHz = source["lowShelfHz"];
	        this.lowShelfDb = source["lowShelfDb"];
	        this.presenceHz = source["presenceHz"];
	        this.presenceDb = source["presenceDb"];
	        this.presenceQ = source["presenceQ"];
	        this.highShelfHz = source["highShelfHz"];
	        this.highShelfDb = source["highShelfDb"];
	        this.compThresholdDb = source["compThresholdDb"];
	        this.compRatio = source["compRatio"];
	        this.compAttackMs = source["compAttackMs"];
	        this.compReleaseMs = source["compReleaseMs"];
	        this.drive = source["drive"];
	    }
	}
	export class PASetup {
	    paDirectivity: string;
	    paHorizDeg: number;
	    paVertDeg: number;
	    arrayElements: number;
	    arrayLengthM: number;
	    arraySplayDeg: number;
	    arrayCurve: number;
	
	    static createFrom(source: any = {}) {
	        return new PASetup(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.paDirectivity = source["paDirectivity"];
	        this.paHorizDeg = source["paHorizDeg"];
	        this.paVertDeg = source["paVertDeg"];
	        this.arrayElements = source["arrayElements"];
	        this.arrayLengthM = source["arrayLengthM"];
	        this.arraySplayDeg = source["arraySplayDeg"];
	        this.arrayCurve = source["arrayCurve"];
	    }
	}
	export class Reverb {
	    mix: number;
	    preDelayMs: number;
	    decayScale: number;
	    highDampHz: number;
	    lowCoherence: number;
	    lowDecayScale: number;
	    lowLevelDb: number;
	    lowCrossoverHz: number;
	    highDecayScale: number;
	    highDecayHz: number;
	    buildUpMs: number;
	    lowBuildUpMs: number;
	    earlyMix: number;
	    earlyOrder: number;
	    ceilingHeightM: number;
	    wallMaterial: string;
	    audienceDensity: number;
	    paCoupling: number;
	    fillCoupling: number;
	    subCoupling: number;
	
	    static createFrom(source: any = {}) {
	        return new Reverb(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mix = source["mix"];
	        this.preDelayMs = source["preDelayMs"];
	        this.decayScale = source["decayScale"];
	        this.highDampHz = source["highDampHz"];
	        this.lowCoherence = source["lowCoherence"];
	        this.lowDecayScale = source["lowDecayScale"];
	        this.lowLevelDb = source["lowLevelDb"];
	        this.lowCrossoverHz = source["lowCrossoverHz"];
	        this.highDecayScale = source["highDecayScale"];
	        this.highDecayHz = source["highDecayHz"];
	        this.buildUpMs = source["buildUpMs"];
	        this.lowBuildUpMs = source["lowBuildUpMs"];
	        this.earlyMix = source["earlyMix"];
	        this.earlyOrder = source["earlyOrder"];
	        this.ceilingHeightM = source["ceilingHeightM"];
	        this.wallMaterial = source["wallMaterial"];
	        this.audienceDensity = source["audienceDensity"];
	        this.paCoupling = source["paCoupling"];
	        this.fillCoupling = source["fillCoupling"];
	        this.subCoupling = source["subCoupling"];
	    }
	}
	export class Spatial {
	    hrirSet: string;
	    headShadow: number;
	    distanceRolloff: number;
	    airAbsorption: number;
	    airCompensation: number;
	    airCompensationMaxDb: number;
	    directLevelDb: number;
	    paDirectivity: string;
	    paHorizDeg: number;
	    paVertDeg: number;
	    arrayElements: number;
	    arrayLengthM: number;
	    arraySplayDeg: number;
	    arrayCurve: number;
	
	    static createFrom(source: any = {}) {
	        return new Spatial(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.hrirSet = source["hrirSet"];
	        this.headShadow = source["headShadow"];
	        this.distanceRolloff = source["distanceRolloff"];
	        this.airAbsorption = source["airAbsorption"];
	        this.airCompensation = source["airCompensation"];
	        this.airCompensationMaxDb = source["airCompensationMaxDb"];
	        this.directLevelDb = source["directLevelDb"];
	        this.paDirectivity = source["paDirectivity"];
	        this.paHorizDeg = source["paHorizDeg"];
	        this.paVertDeg = source["paVertDeg"];
	        this.arrayElements = source["arrayElements"];
	        this.arrayLengthM = source["arrayLengthM"];
	        this.arraySplayDeg = source["arraySplayDeg"];
	        this.arrayCurve = source["arrayCurve"];
	    }
	}
	export class Sub {
	    enabled: string;
	    levelDb: number;
	    crossoverHz: number;
	    model: string;
	    reflectionMix: number;
	    modeMix: number;
	    alignment: string;
	
	    static createFrom(source: any = {}) {
	        return new Sub(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.levelDb = source["levelDb"];
	        this.crossoverHz = source["crossoverHz"];
	        this.model = source["model"];
	        this.reflectionMix = source["reflectionMix"];
	        this.modeMix = source["modeMix"];
	        this.alignment = source["alignment"];
	    }
	}
	export class Speaker {
	    id: string;
	    x: number;
	    y: number;
	    z: number;
	    aimYawDeg?: number;
	    aimTiltDeg?: number;
	    subDelayMs?: number;
	    subPolarity?: string;
	    subGainDb?: number;
	
	    static createFrom(source: any = {}) {
	        return new Speaker(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.x = source["x"];
	        this.y = source["y"];
	        this.z = source["z"];
	        this.aimYawDeg = source["aimYawDeg"];
	        this.aimTiltDeg = source["aimTiltDeg"];
	        this.subDelayMs = source["subDelayMs"];
	        this.subPolarity = source["subPolarity"];
	        this.subGainDb = source["subGainDb"];
	    }
	}
	export class Venue {
	    preset: string;
	    speakers: Speaker[];
	    subs: Speaker[];
	    fills?: Fill[];
	    mainMuted?: boolean;
	    subMuted?: boolean;
	    solo?: string;
	
	    static createFrom(source: any = {}) {
	        return new Venue(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.preset = source["preset"];
	        this.speakers = this.convertValues(source["speakers"], Speaker);
	        this.subs = this.convertValues(source["subs"], Speaker);
	        this.fills = this.convertValues(source["fills"], Fill);
	        this.mainMuted = source["mainMuted"];
	        this.subMuted = source["subMuted"];
	        this.solo = source["solo"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class Source {
	    id: string;
	    path: string;
	    role: string;
	    gainDb: number;
	
	    static createFrom(source: any = {}) {
	        return new Source(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.path = source["path"];
	        this.role = source["role"];
	        this.gainDb = source["gainDb"];
	    }
	}
	export class Project {
	    version: number;
	    sources: Source[];
	    venue: Venue;
	    listener: Listener;
	    pa: PA;
	    sub: Sub;
	    spatial: Spatial;
	    reverb: Reverb;
	    output: Output;
	
	    static createFrom(source: any = {}) {
	        return new Project(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.sources = this.convertValues(source["sources"], Source);
	        this.venue = this.convertValues(source["venue"], Venue);
	        this.listener = this.convertValues(source["listener"], Listener);
	        this.pa = this.convertValues(source["pa"], PA);
	        this.sub = this.convertValues(source["sub"], Sub);
	        this.spatial = this.convertValues(source["spatial"], Spatial);
	        this.reverb = this.convertValues(source["reverb"], Reverb);
	        this.output = this.convertValues(source["output"], Output);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	
	export class SoundPresetInfo {
	    name: string;
	    readOnly: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SoundPresetInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.readOnly = source["readOnly"];
	    }
	}
	
	
	
	
	export class SubSetup {
	    model: string;
	    alignment: string;
	
	    static createFrom(source: any = {}) {
	        return new SubSetup(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.model = source["model"];
	        this.alignment = source["alignment"];
	    }
	}

}

export namespace render {
	
	export class ArrayBandCoverage {
	    hz: number;
	    frontDb: number;
	    centerDb: number;
	    rearDb: number;
	    sideDb: number;
	
	    static createFrom(source: any = {}) {
	        return new ArrayBandCoverage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.hz = source["hz"];
	        this.frontDb = source["frontDb"];
	        this.centerDb = source["centerDb"];
	        this.rearDb = source["rearDb"];
	        this.sideDb = source["sideDb"];
	    }
	}
	export class ArrayCoverage {
	    spreadDb: number;
	    centerBandSpreadDb: number;
	    bands: ArrayBandCoverage[];
	
	    static createFrom(source: any = {}) {
	        return new ArrayCoverage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.spreadDb = source["spreadDb"];
	        this.centerBandSpreadDb = source["centerBandSpreadDb"];
	        this.bands = this.convertValues(source["bands"], ArrayBandCoverage);
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class ArraySuggestion {
	    project: project.Project;
	    tiltDeg: number;
	    splayDeg: number;
	    curve: number;
	    before: ArrayCoverage;
	    after: ArrayCoverage;
	    changedMode: boolean;
	    noChangeNeeded: boolean;
	    unavailable: boolean;
	    improvementDb: number;
	    clamped: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ArraySuggestion(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.project = this.convertValues(source["project"], project.Project);
	        this.tiltDeg = source["tiltDeg"];
	        this.splayDeg = source["splayDeg"];
	        this.curve = source["curve"];
	        this.before = this.convertValues(source["before"], ArrayCoverage);
	        this.after = this.convertValues(source["after"], ArrayCoverage);
	        this.changedMode = source["changedMode"];
	        this.noChangeNeeded = source["noChangeNeeded"];
	        this.unavailable = source["unavailable"];
	        this.improvementDb = source["improvementDb"];
	        this.clamped = source["clamped"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class FillGainSuggestion {
	    gainDb: number;
	    rawGainDb: number;
	    capped: boolean;
	    targetRelDb: number;
	    mainDb: number;
	    centerMainDb: number;
	    fillZeroDb: number;
	    fillMinusMainDb: number;
	    currentFillMinusMainDb: number;
	    hasCurrentFillDb: boolean;
	    points: number[][];
	    bandsHz: number[];
	
	    static createFrom(source: any = {}) {
	        return new FillGainSuggestion(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.gainDb = source["gainDb"];
	        this.rawGainDb = source["rawGainDb"];
	        this.capped = source["capped"];
	        this.targetRelDb = source["targetRelDb"];
	        this.mainDb = source["mainDb"];
	        this.centerMainDb = source["centerMainDb"];
	        this.fillZeroDb = source["fillZeroDb"];
	        this.fillMinusMainDb = source["fillMinusMainDb"];
	        this.currentFillMinusMainDb = source["currentFillMinusMainDb"];
	        this.hasCurrentFillDb = source["hasCurrentFillDb"];
	        this.points = source["points"];
	        this.bandsHz = source["bandsHz"];
	    }
	}
	export class MainHeatmap {
	    levelDb: number[];
	    interferenceDb: number[];
	    refDb: number;
	    cols: number;
	    rows: number;
	    hz: number;
	
	    static createFrom(source: any = {}) {
	        return new MainHeatmap(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.levelDb = source["levelDb"];
	        this.interferenceDb = source["interferenceDb"];
	        this.refDb = source["refDb"];
	        this.cols = source["cols"];
	        this.rows = source["rows"];
	        this.hz = source["hz"];
	    }
	}
	export class MainHeatmapRequest {
	    hz: number;
	    cols: number;
	    rows: number;
	    speakerIndex: number;
	    target?: string;
	    fillIndex?: number;
	    signal: string;
	
	    static createFrom(source: any = {}) {
	        return new MainHeatmapRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.hz = source["hz"];
	        this.cols = source["cols"];
	        this.rows = source["rows"];
	        this.speakerIndex = source["speakerIndex"];
	        this.target = source["target"];
	        this.fillIndex = source["fillIndex"];
	        this.signal = source["signal"];
	    }
	}
	export class MainSeatLevel {
	    levelDb: number;
	    interferenceDb: number;
	    refDb: number;
	
	    static createFrom(source: any = {}) {
	        return new MainSeatLevel(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.levelDb = source["levelDb"];
	        this.interferenceDb = source["interferenceDb"];
	        this.refDb = source["refDb"];
	    }
	}

}

export namespace settings {
	
	export class Settings {
	    version: number;
	    cacheEnabled: boolean;
	    cacheDir: string;
	
	    static createFrom(source: any = {}) {
	        return new Settings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.cacheEnabled = source["cacheEnabled"];
	        this.cacheDir = source["cacheDir"];
	    }
	}

}

export namespace venue {
	
	export class FillDelaySuggestion {
	    delayMs: number;
	    rawDelayMs: number;
	    shortfallMs: number;
	    negative: boolean;
	    capped: boolean;
	    point: number[];
	    offsetMs: number;
	
	    static createFrom(source: any = {}) {
	        return new FillDelaySuggestion(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.delayMs = source["delayMs"];
	        this.rawDelayMs = source["rawDelayMs"];
	        this.shortfallMs = source["shortfallMs"];
	        this.negative = source["negative"];
	        this.capped = source["capped"];
	        this.point = source["point"];
	        this.offsetMs = source["offsetMs"];
	    }
	}
	export class Preset {
	    id: string;
	    name: string;
	    widthM: number;
	    depthM: number;
	    heightM: number;
	    wallMaterial: string;
	    audienceDensity: number;
	    speakers: project.Speaker[];
	    subs: project.Speaker[];
	    pa: project.PASetup;
	    subSetup: project.SubSetup;
	    reverb: project.Reverb;
	    rt60Sec: number;
	    volumeM3: number;
	    q: number;
	
	    static createFrom(source: any = {}) {
	        return new Preset(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.widthM = source["widthM"];
	        this.depthM = source["depthM"];
	        this.heightM = source["heightM"];
	        this.wallMaterial = source["wallMaterial"];
	        this.audienceDensity = source["audienceDensity"];
	        this.speakers = this.convertValues(source["speakers"], project.Speaker);
	        this.subs = this.convertValues(source["subs"], project.Speaker);
	        this.pa = this.convertValues(source["pa"], project.PASetup);
	        this.subSetup = this.convertValues(source["subSetup"], project.SubSetup);
	        this.reverb = this.convertValues(source["reverb"], project.Reverb);
	        this.rt60Sec = source["rt60Sec"];
	        this.volumeM3 = source["volumeM3"];
	        this.q = source["q"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}
	export class SubPairTiming {
	    frontId: string;
	    rearId: string;
	    spacingMs: number;
	    configuredDiffMs: number;
	    effectiveDiffMs: number;
	    fohDiffMs: number;
	
	    static createFrom(source: any = {}) {
	        return new SubPairTiming(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.frontId = source["frontId"];
	        this.rearId = source["rearId"];
	        this.spacingMs = source["spacingMs"];
	        this.configuredDiffMs = source["configuredDiffMs"];
	        this.effectiveDiffMs = source["effectiveDiffMs"];
	        this.fohDiffMs = source["fohDiffMs"];
	    }
	}
	export class SubUnitTiming {
	    id: string;
	    configuredMs: number;
	    autoMs: number;
	    effectiveMs: number;
	    fohArrivalMs: number;
	    inverted: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SubUnitTiming(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.configuredMs = source["configuredMs"];
	        this.autoMs = source["autoMs"];
	        this.effectiveMs = source["effectiveMs"];
	        this.fohArrivalMs = source["fohArrivalMs"];
	        this.inverted = source["inverted"];
	    }
	}
	export class SubTiming {
	    units: SubUnitTiming[];
	    pairs: SubPairTiming[];
	    crossoverHz: number;
	    phaseDiffDeg: number;
	    dropDb: number;
	    commonDelayMs: number;
	    proposedCommonMs: number;
	    capped: boolean;
	    guarded: string;
	    currentCancelled: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SubTiming(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.units = this.convertValues(source["units"], SubUnitTiming);
	        this.pairs = this.convertValues(source["pairs"], SubPairTiming);
	        this.crossoverHz = source["crossoverHz"];
	        this.phaseDiffDeg = source["phaseDiffDeg"];
	        this.dropDb = source["dropDb"];
	        this.commonDelayMs = source["commonDelayMs"];
	        this.proposedCommonMs = source["proposedCommonMs"];
	        this.capped = source["capped"];
	        this.guarded = source["guarded"];
	        this.currentCancelled = source["currentCancelled"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

