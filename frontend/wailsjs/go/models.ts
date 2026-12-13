export namespace allowlist {
	
	export class CommandRule {
	    program: string;
	    subcommands?: string[];
	    args?: string[];
	    decision: string;
	    description?: string;
	
	    static createFrom(source: any = {}) {
	        return new CommandRule(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.program = source["program"];
	        this.subcommands = source["subcommands"];
	        this.args = source["args"];
	        this.decision = source["decision"];
	        this.description = source["description"];
	    }
	}
	export class Allowlist {
	    name: string;
	    description?: string;
	    auto_approve: string[];
	    always_deny: string[];
	    command_rules?: CommandRule[];
	    default_action: string;
	
	    static createFrom(source: any = {}) {
	        return new Allowlist(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.description = source["description"];
	        this.auto_approve = source["auto_approve"];
	        this.always_deny = source["always_deny"];
	        this.command_rules = this.convertValues(source["command_rules"], CommandRule);
	        this.default_action = source["default_action"];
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
	export class AllowlistInfo {
	    slug: string;
	    name: string;
	    description?: string;
	    ruleCount: number;
	
	    static createFrom(source: any = {}) {
	        return new AllowlistInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.slug = source["slug"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.ruleCount = source["ruleCount"];
	    }
	}

}

export namespace apidto {
	
	export class ACPAuthEnvVar {
	    name: string;
	    label?: string;
	    optional?: boolean;
	    secret?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ACPAuthEnvVar(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.label = source["label"];
	        this.optional = source["optional"];
	        this.secret = source["secret"];
	    }
	}
	export class ACPLoginMethod {
	    id: string;
	    name?: string;
	    description?: string;
	    command?: string;
	    env_vars?: ACPAuthEnvVar[];
	    credential_provider?: string;
	
	    static createFrom(source: any = {}) {
	        return new ACPLoginMethod(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.command = source["command"];
	        this.env_vars = this.convertValues(source["env_vars"], ACPAuthEnvVar);
	        this.credential_provider = source["credential_provider"];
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
	export class ACPAgentHealth {
	    state: string;
	    agent_name?: string;
	    agent_version?: string;
	    login_methods?: ACPLoginMethod[];
	    login_command?: string;
	    work_dir?: string;
	    latency_ms: number;
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new ACPAgentHealth(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.state = source["state"];
	        this.agent_name = source["agent_name"];
	        this.agent_version = source["agent_version"];
	        this.login_methods = this.convertValues(source["login_methods"], ACPLoginMethod);
	        this.login_command = source["login_command"];
	        this.work_dir = source["work_dir"];
	        this.latency_ms = source["latency_ms"];
	        this.error = source["error"];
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
	export class ACPAgentSetup {
	    found: boolean;
	    detectable: boolean;
	    command: string;
	    args: string[];
	    version?: string;
	    source?: string;
	    login_command?: string;
	    searched?: string[];
	    work_dir?: string;
	
	    static createFrom(source: any = {}) {
	        return new ACPAgentSetup(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.found = source["found"];
	        this.detectable = source["detectable"];
	        this.command = source["command"];
	        this.args = source["args"];
	        this.version = source["version"];
	        this.source = source["source"];
	        this.login_command = source["login_command"];
	        this.searched = source["searched"];
	        this.work_dir = source["work_dir"];
	    }
	}
	
	export class ACPCatalogAgent {
	    id: string;
	    name: string;
	    version?: string;
	    description?: string;
	    authors?: string[];
	    license?: string;
	    website?: string;
	    repository?: string;
	    distributions: string[];
	    runtime?: string;
	    runtime_found: boolean;
	    runtime_path?: string;
	    integrity: string;
	    state: string;
	    state_detail?: string;
	    detected_version?: string;
	    installed_by_app?: boolean;
	    installed_version?: string;
	    installed_unverified?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ACPCatalogAgent(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.version = source["version"];
	        this.description = source["description"];
	        this.authors = source["authors"];
	        this.license = source["license"];
	        this.website = source["website"];
	        this.repository = source["repository"];
	        this.distributions = source["distributions"];
	        this.runtime = source["runtime"];
	        this.runtime_found = source["runtime_found"];
	        this.runtime_path = source["runtime_path"];
	        this.integrity = source["integrity"];
	        this.state = source["state"];
	        this.state_detail = source["state_detail"];
	        this.detected_version = source["detected_version"];
	        this.installed_by_app = source["installed_by_app"];
	        this.installed_version = source["installed_version"];
	        this.installed_unverified = source["installed_unverified"];
	    }
	}
	export class ACPCatalog {
	    version?: string;
	    agents: ACPCatalogAgent[];
	    fetched_at?: string;
	    age_seconds: number;
	    from_cache: boolean;
	    stale: boolean;
	    reason_code?: string;
	    reason_detail?: string;
	    platform?: string;
	
	    static createFrom(source: any = {}) {
	        return new ACPCatalog(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.agents = this.convertValues(source["agents"], ACPCatalogAgent);
	        this.fetched_at = source["fetched_at"];
	        this.age_seconds = source["age_seconds"];
	        this.from_cache = source["from_cache"];
	        this.stale = source["stale"];
	        this.reason_code = source["reason_code"];
	        this.reason_detail = source["reason_detail"];
	        this.platform = source["platform"];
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
	
	export class ACPInstallConfirmation {
	    distribution?: string;
	    origin?: string;
	    sha256?: string;
	    accept_unverified?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ACPInstallConfirmation(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.distribution = source["distribution"];
	        this.origin = source["origin"];
	        this.sha256 = source["sha256"];
	        this.accept_unverified = source["accept_unverified"];
	    }
	}
	export class ACPInstallation {
	    agent_id: string;
	    name: string;
	    version: string;
	    distribution: string;
	    target: string;
	    command: string;
	    args: string[];
	    dir: string;
	    env?: Record<string, string>;
	    sha256?: string;
	    sha256_origin?: string;
	    disk_bytes?: number;
	    installed_at: string;
	
	    static createFrom(source: any = {}) {
	        return new ACPInstallation(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.agent_id = source["agent_id"];
	        this.name = source["name"];
	        this.version = source["version"];
	        this.distribution = source["distribution"];
	        this.target = source["target"];
	        this.command = source["command"];
	        this.args = source["args"];
	        this.dir = source["dir"];
	        this.env = source["env"];
	        this.sha256 = source["sha256"];
	        this.sha256_origin = source["sha256_origin"];
	        this.disk_bytes = source["disk_bytes"];
	        this.installed_at = source["installed_at"];
	    }
	}
	export class ACPRuntimeStatus {
	    name: string;
	    required: boolean;
	    found: boolean;
	    path?: string;
	    version?: string;
	    searched?: string[];
	
	    static createFrom(source: any = {}) {
	        return new ACPRuntimeStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.required = source["required"];
	        this.found = source["found"];
	        this.path = source["path"];
	        this.version = source["version"];
	        this.searched = source["searched"];
	    }
	}
	export class ACPInstallPlan {
	    agent_id: string;
	    name: string;
	    version: string;
	    distribution: string;
	    origin: string;
	    bytes?: number;
	    target?: string;
	    sha256?: string;
	    unverified?: boolean;
	    dir: string;
	    install_command?: string;
	    run_args: string[];
	    runtime: ACPRuntimeStatus;
	    can_install: boolean;
	    reason?: string;
	    installed?: ACPInstallation;
	    update: boolean;
	    can_update: boolean;
	    update_reason?: string;
	    installing: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ACPInstallPlan(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.agent_id = source["agent_id"];
	        this.name = source["name"];
	        this.version = source["version"];
	        this.distribution = source["distribution"];
	        this.origin = source["origin"];
	        this.bytes = source["bytes"];
	        this.target = source["target"];
	        this.sha256 = source["sha256"];
	        this.unverified = source["unverified"];
	        this.dir = source["dir"];
	        this.install_command = source["install_command"];
	        this.run_args = source["run_args"];
	        this.runtime = this.convertValues(source["runtime"], ACPRuntimeStatus);
	        this.can_install = source["can_install"];
	        this.reason = source["reason"];
	        this.installed = this.convertValues(source["installed"], ACPInstallation);
	        this.update = source["update"];
	        this.can_update = source["can_update"];
	        this.update_reason = source["update_reason"];
	        this.installing = source["installing"];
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
	
	
	
	export class AgentCommand {
	    name: string;
	    description?: string;
	    acceptsInput: boolean;
	
	    static createFrom(source: any = {}) {
	        return new AgentCommand(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.description = source["description"];
	        this.acceptsInput = source["acceptsInput"];
	    }
	}
	export class AgentConfigValue {
	    value: string;
	    name?: string;
	
	    static createFrom(source: any = {}) {
	        return new AgentConfigValue(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.value = source["value"];
	        this.name = source["name"];
	    }
	}
	export class AgentConfigOption {
	    id: string;
	    name?: string;
	    category?: string;
	    currentValue: string;
	    kind: string;
	    currentBool?: boolean;
	    values: AgentConfigValue[];
	
	    static createFrom(source: any = {}) {
	        return new AgentConfigOption(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.category = source["category"];
	        this.currentValue = source["currentValue"];
	        this.kind = source["kind"];
	        this.currentBool = source["currentBool"];
	        this.values = this.convertValues(source["values"], AgentConfigValue);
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
	
	export class AgentSessionCommands {
	    conversationId: string;
	    commands: AgentCommand[];
	
	    static createFrom(source: any = {}) {
	        return new AgentSessionCommands(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.conversationId = source["conversationId"];
	        this.commands = this.convertValues(source["commands"], AgentCommand);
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
	export class AgentSessionOptions {
	    conversationId: string;
	    available: boolean;
	    options: AgentConfigOption[];
	
	    static createFrom(source: any = {}) {
	        return new AgentSessionOptions(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.conversationId = source["conversationId"];
	        this.available = source["available"];
	        this.options = this.convertValues(source["options"], AgentConfigOption);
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
	export class AgentWorkDir {
	    conversationId: string;
	    available: boolean;
	    dir: string;
	    workspaceDir: string;
	    pinned: boolean;
	    sessionDir?: string;
	
	    static createFrom(source: any = {}) {
	        return new AgentWorkDir(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.conversationId = source["conversationId"];
	        this.available = source["available"];
	        this.dir = source["dir"];
	        this.workspaceDir = source["workspaceDir"];
	        this.pinned = source["pinned"];
	        this.sessionDir = source["sessionDir"];
	    }
	}
	export class CanonicalMetadata {
	    canResumeTools?: boolean;
	    canResumeAfterOutputLimit?: boolean;
	    thinking?: boolean;
	    terminalReason?: string;
	    createdAt: string;
	    source?: string;
	    childCount?: number;
	    cacheReadTokens?: number;
	    cacheWriteTokens?: number;
	    cacheMissTokens?: number;
	    role: string;
	    pinned?: boolean;
	    model?: string;
	    promptTokens?: number;
	    completionTokens?: number;
	    totalTokens?: number;
	
	    static createFrom(source: any = {}) {
	        return new CanonicalMetadata(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.canResumeTools = source["canResumeTools"];
	        this.canResumeAfterOutputLimit = source["canResumeAfterOutputLimit"];
	        this.thinking = source["thinking"];
	        this.terminalReason = source["terminalReason"];
	        this.createdAt = source["createdAt"];
	        this.source = source["source"];
	        this.childCount = source["childCount"];
	        this.cacheReadTokens = source["cacheReadTokens"];
	        this.cacheWriteTokens = source["cacheWriteTokens"];
	        this.cacheMissTokens = source["cacheMissTokens"];
	        this.role = source["role"];
	        this.pinned = source["pinned"];
	        this.model = source["model"];
	        this.promptTokens = source["promptTokens"];
	        this.completionTokens = source["completionTokens"];
	        this.totalTokens = source["totalTokens"];
	    }
	}
	export class TurnSegmentToolCall {
	    invocationId: string;
	    callId: string;
	    name: string;
	    origin?: string;
	    serverLabel?: string;
	    status: string;
	    iteration?: number;
	    durationMs?: number;
	    inputPreview?: string;
	    outputPreview?: string;
	    inputBytes?: number;
	    outputBytes?: number;
	    hasDetails: boolean;
	    resultAvailability: string;
	    hasSearchResults?: boolean;
	    searchResultCount?: number;
	    catalogAction?: string;
	    securityOutcome?: string;
	
	    static createFrom(source: any = {}) {
	        return new TurnSegmentToolCall(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.invocationId = source["invocationId"];
	        this.callId = source["callId"];
	        this.name = source["name"];
	        this.origin = source["origin"];
	        this.serverLabel = source["serverLabel"];
	        this.status = source["status"];
	        this.iteration = source["iteration"];
	        this.durationMs = source["durationMs"];
	        this.inputPreview = source["inputPreview"];
	        this.outputPreview = source["outputPreview"];
	        this.inputBytes = source["inputBytes"];
	        this.outputBytes = source["outputBytes"];
	        this.hasDetails = source["hasDetails"];
	        this.resultAvailability = source["resultAvailability"];
	        this.hasSearchResults = source["hasSearchResults"];
	        this.searchResultCount = source["searchResultCount"];
	        this.catalogAction = source["catalogAction"];
	        this.securityOutcome = source["securityOutcome"];
	    }
	}
	export class CanonicalSegment {
	    conclusion?: boolean;
	    segmentId: string;
	    kind: string;
	    text?: string;
	    invocations?: TurnSegmentToolCall[];
	
	    static createFrom(source: any = {}) {
	        return new CanonicalSegment(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.conclusion = source["conclusion"];
	        this.segmentId = source["segmentId"];
	        this.kind = source["kind"];
	        this.text = source["text"];
	        this.invocations = this.convertValues(source["invocations"], TurnSegmentToolCall);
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
	export class TimelineRecoveryReference {
	    projectionId: string;
	    incarnation: string;
	    turnId: string;
	    executionId: string;
	
	    static createFrom(source: any = {}) {
	        return new TimelineRecoveryReference(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.projectionId = source["projectionId"];
	        this.incarnation = source["incarnation"];
	        this.turnId = source["turnId"];
	        this.executionId = source["executionId"];
	    }
	}
	export class CanonicalItem {
	    executionId?: string;
	    recoveryReference?: TimelineRecoveryReference;
	    itemId: string;
	    scopeParentId?: string;
	    turnId?: string;
	    representativeMessageId?: string;
	    revision: string;
	    state?: string;
	    durability?: string;
	    segments: CanonicalSegment[];
	    metadata: CanonicalMetadata;
	
	    static createFrom(source: any = {}) {
	        return new CanonicalItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.executionId = source["executionId"];
	        this.recoveryReference = this.convertValues(source["recoveryReference"], TimelineRecoveryReference);
	        this.itemId = source["itemId"];
	        this.scopeParentId = source["scopeParentId"];
	        this.turnId = source["turnId"];
	        this.representativeMessageId = source["representativeMessageId"];
	        this.revision = source["revision"];
	        this.state = source["state"];
	        this.durability = source["durability"];
	        this.segments = this.convertValues(source["segments"], CanonicalSegment);
	        this.metadata = this.convertValues(source["metadata"], CanonicalMetadata);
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
	
	export class CanonicalOperation {
	    kind: string;
	    itemId: string;
	    revision: string;
	    item?: CanonicalItem;
	    segmentId?: string;
	    text?: string;
	    segment?: CanonicalSegment;
	
	    static createFrom(source: any = {}) {
	        return new CanonicalOperation(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.kind = source["kind"];
	        this.itemId = source["itemId"];
	        this.revision = source["revision"];
	        this.item = this.convertValues(source["item"], CanonicalItem);
	        this.segmentId = source["segmentId"];
	        this.text = source["text"];
	        this.segment = this.convertValues(source["segment"], CanonicalSegment);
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
	
	export class ChatSpeakRequest {
	    conversationId: string;
	    messageId?: string;
	    profileSlug?: string;
	    role: string;
	    text: string;
	    origin: string;
	    interrupt?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ChatSpeakRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.conversationId = source["conversationId"];
	        this.messageId = source["messageId"];
	        this.profileSlug = source["profileSlug"];
	        this.role = source["role"];
	        this.text = source["text"];
	        this.origin = source["origin"];
	        this.interrupt = source["interrupt"];
	    }
	}
	export class CleanupLegacyChannelJSONItem {
	    path: string;
	    kind: string;
	    slug?: string;
	    reason: string;
	
	    static createFrom(source: any = {}) {
	        return new CleanupLegacyChannelJSONItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.kind = source["kind"];
	        this.slug = source["slug"];
	        this.reason = source["reason"];
	    }
	}
	export class CleanupLegacyChannelJSONOptions {
	    confirm: boolean;
	    noBackup: boolean;
	
	    static createFrom(source: any = {}) {
	        return new CleanupLegacyChannelJSONOptions(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.confirm = source["confirm"];
	        this.noBackup = source["noBackup"];
	    }
	}
	export class CleanupLegacyChannelJSONResult {
	    dryRun: boolean;
	    eligible: CleanupLegacyChannelJSONItem[];
	    removed: string[];
	    backedUpTo?: string;
	    skipped: CleanupLegacyChannelJSONItem[];
	    errors: string[];
	    warnings: string[];
	
	    static createFrom(source: any = {}) {
	        return new CleanupLegacyChannelJSONResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.dryRun = source["dryRun"];
	        this.eligible = this.convertValues(source["eligible"], CleanupLegacyChannelJSONItem);
	        this.removed = source["removed"];
	        this.backedUpTo = source["backedUpTo"];
	        this.skipped = this.convertValues(source["skipped"], CleanupLegacyChannelJSONItem);
	        this.errors = source["errors"];
	        this.warnings = source["warnings"];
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
	export class CommandCatalogDetail {
	    id: string;
	    name: string;
	    description: string;
	    category: string;
	    aliases: string[];
	    icon: string;
	    effect: string;
	    risk: string;
	    decision: string;
	    available: boolean;
	    availabilityStatus: string;
	    availabilityReason: string;
	    readinessReason?: string;
	    allowedSources: string[];
	    scopes: string[];
	    presentationVersion: string;
	    argumentsSchema?: any;
	    resultSchema?: any;
	    hasMutableTarget: boolean;
	    mutatesEffectiveCapability: boolean;
	    contextNone: boolean;
	
	    static createFrom(source: any = {}) {
	        return new CommandCatalogDetail(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.category = source["category"];
	        this.aliases = source["aliases"];
	        this.icon = source["icon"];
	        this.effect = source["effect"];
	        this.risk = source["risk"];
	        this.decision = source["decision"];
	        this.available = source["available"];
	        this.availabilityStatus = source["availabilityStatus"];
	        this.availabilityReason = source["availabilityReason"];
	        this.readinessReason = source["readinessReason"];
	        this.allowedSources = source["allowedSources"];
	        this.scopes = source["scopes"];
	        this.presentationVersion = source["presentationVersion"];
	        this.argumentsSchema = source["argumentsSchema"];
	        this.resultSchema = source["resultSchema"];
	        this.hasMutableTarget = source["hasMutableTarget"];
	        this.mutatesEffectiveCapability = source["mutatesEffectiveCapability"];
	        this.contextNone = source["contextNone"];
	    }
	}
	export class CommandCatalogFilter {
	    locale: string;
	    query: string;
	    source: string;
	
	    static createFrom(source: any = {}) {
	        return new CommandCatalogFilter(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.locale = source["locale"];
	        this.query = source["query"];
	        this.source = source["source"];
	    }
	}
	export class CommandCatalogItem {
	    id: string;
	    name: string;
	    description: string;
	    category: string;
	    aliases: string[];
	    icon: string;
	    effect: string;
	    risk: string;
	    decision: string;
	    available: boolean;
	    availabilityStatus: string;
	    availabilityReason: string;
	    readinessReason?: string;
	    allowedSources: string[];
	    scopes: string[];
	    presentationVersion: string;
	
	    static createFrom(source: any = {}) {
	        return new CommandCatalogItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.category = source["category"];
	        this.aliases = source["aliases"];
	        this.icon = source["icon"];
	        this.effect = source["effect"];
	        this.risk = source["risk"];
	        this.decision = source["decision"];
	        this.available = source["available"];
	        this.availabilityStatus = source["availabilityStatus"];
	        this.availabilityReason = source["availabilityReason"];
	        this.readinessReason = source["readinessReason"];
	        this.allowedSources = source["allowedSources"];
	        this.scopes = source["scopes"];
	        this.presentationVersion = source["presentationVersion"];
	    }
	}
	export class ConversationChannel {
	    channel: string;
	    contactId: string;
	
	    static createFrom(source: any = {}) {
	        return new ConversationChannel(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.channel = source["channel"];
	        this.contactId = source["contactId"];
	    }
	}
	export class ConversationSummaryInfo {
	    summary: string;
	    summary_up_to_message_id: string;
	    summarizing_in_progress: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ConversationSummaryInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.summary = source["summary"];
	        this.summary_up_to_message_id = source["summary_up_to_message_id"];
	        this.summarizing_in_progress = source["summarizing_in_progress"];
	    }
	}
	export class CredentialInput {
	    source: string;
	    sourceConfig?: credentials.SourceConfig;
	    pattern: string;
	    type: string;
	    token?: string;
	    username?: string;
	    password?: string;
	    headerName?: string;
	    headerValue?: string;
	
	    static createFrom(source: any = {}) {
	        return new CredentialInput(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.source = source["source"];
	        this.sourceConfig = this.convertValues(source["sourceConfig"], credentials.SourceConfig);
	        this.pattern = source["pattern"];
	        this.type = source["type"];
	        this.token = source["token"];
	        this.username = source["username"];
	        this.password = source["password"];
	        this.headerName = source["headerName"];
	        this.headerValue = source["headerValue"];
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
	export class CreateLLMProviderRequest {
	    credential_from_provider_id?: string;
	    credential?: CredentialInput;
	    auth_mode?: string;
	    id: string;
	    name: string;
	    type: string;
	    base_url: string;
	    api_key?: string;
	    stream_idle_timeout_seconds?: number;
	    default_model?: string;
	    api_format?: string;
	    server_profile_id?: string;
	    model_aliases?: Record<string, string>;
	    insecure_http_authorized_url?: string;
	    reasoning_content_mode?: string;
	    acp_command?: string;
	    acp_args?: string[];
	    acp_agent_id?: string;
	    acp_credential_env?: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new CreateLLMProviderRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.credential_from_provider_id = source["credential_from_provider_id"];
	        this.credential = this.convertValues(source["credential"], CredentialInput);
	        this.auth_mode = source["auth_mode"];
	        this.id = source["id"];
	        this.name = source["name"];
	        this.type = source["type"];
	        this.base_url = source["base_url"];
	        this.api_key = source["api_key"];
	        this.stream_idle_timeout_seconds = source["stream_idle_timeout_seconds"];
	        this.default_model = source["default_model"];
	        this.api_format = source["api_format"];
	        this.server_profile_id = source["server_profile_id"];
	        this.model_aliases = source["model_aliases"];
	        this.insecure_http_authorized_url = source["insecure_http_authorized_url"];
	        this.reasoning_content_mode = source["reasoning_content_mode"];
	        this.acp_command = source["acp_command"];
	        this.acp_args = source["acp_args"];
	        this.acp_agent_id = source["acp_agent_id"];
	        this.acp_credential_env = source["acp_credential_env"];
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
	
	export class CredentialSummary {
	    username?: string;
	    headerName?: string;
	    source: string;
	    sourceConfig?: credentials.SourceConfig;
	    pattern: string;
	    type: string;
	    masked: string;
	    managed: boolean;
	
	    static createFrom(source: any = {}) {
	        return new CredentialSummary(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.username = source["username"];
	        this.headerName = source["headerName"];
	        this.source = source["source"];
	        this.sourceConfig = this.convertValues(source["sourceConfig"], credentials.SourceConfig);
	        this.pattern = source["pattern"];
	        this.type = source["type"];
	        this.masked = source["masked"];
	        this.managed = source["managed"];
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
	export class CustomActionView {
	    id: string;
	    label: string;
	    icon?: string;
	    danger?: boolean;
	    confirm?: string;
	    hasEvent: boolean;
	    hasLink: boolean;
	    hasColumnSurface?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new CustomActionView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.label = source["label"];
	        this.icon = source["icon"];
	        this.danger = source["danger"];
	        this.confirm = source["confirm"];
	        this.hasEvent = source["hasEvent"];
	        this.hasLink = source["hasLink"];
	        this.hasColumnSurface = source["hasColumnSurface"];
	    }
	}
	export class EditorCommandCommitRequest {
	    ticket: string;
	    handoffId: string;
	    token: string;
	    confirmOverwrite: boolean;
	
	    static createFrom(source: any = {}) {
	        return new EditorCommandCommitRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ticket = source["ticket"];
	        this.handoffId = source["handoffId"];
	        this.token = source["token"];
	        this.confirmOverwrite = source["confirmOverwrite"];
	    }
	}
	export class EditorCommandPreparation {
	    token: string;
	    path: string;
	    cancelled: boolean;
	    requiresOverwrite: boolean;
	
	    static createFrom(source: any = {}) {
	        return new EditorCommandPreparation(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.token = source["token"];
	        this.path = source["path"];
	        this.cancelled = source["cancelled"];
	        this.requiresOverwrite = source["requiresOverwrite"];
	    }
	}
	export class FileDialogLabels {
	    title: string;
	    markdownFilter: string;
	    allFilesFilter: string;
	    defaultFilename: string;
	
	    static createFrom(source: any = {}) {
	        return new FileDialogLabels(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.title = source["title"];
	        this.markdownFilter = source["markdownFilter"];
	        this.allFilesFilter = source["allFilesFilter"];
	        this.defaultFilename = source["defaultFilename"];
	    }
	}
	export class EditorCommandPrepareRequest {
	    ticket: string;
	    handoffId: string;
	    content?: string;
	    labels: FileDialogLabels;
	    suggestedFilename?: string;
	
	    static createFrom(source: any = {}) {
	        return new EditorCommandPrepareRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ticket = source["ticket"];
	        this.handoffId = source["handoffId"];
	        this.content = source["content"];
	        this.labels = this.convertValues(source["labels"], FileDialogLabels);
	        this.suggestedFilename = source["suggestedFilename"];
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
	export class EditorOpenResult {
	    path: string;
	    content: string;
	    projected: boolean;
	    format?: string;
	    readOnly: boolean;
	    pages?: number;
	    warnings?: string[];
	    warningCode?: string;
	
	    static createFrom(source: any = {}) {
	        return new EditorOpenResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.content = source["content"];
	        this.projected = source["projected"];
	        this.format = source["format"];
	        this.readOnly = source["readOnly"];
	        this.pages = source["pages"];
	        this.warnings = source["warnings"];
	        this.warningCode = source["warningCode"];
	    }
	}
	export class EditorCommandResult {
	    status: string;
	    tabId: string;
	    path: string;
	    opened?: EditorOpenResult;
	    written: boolean;
	
	    static createFrom(source: any = {}) {
	        return new EditorCommandResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.status = source["status"];
	        this.tabId = source["tabId"];
	        this.path = source["path"];
	        this.opened = this.convertValues(source["opened"], EditorOpenResult);
	        this.written = source["written"];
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
	export class EditorFileInfo {
	    path: string;
	    exists: boolean;
	    isDir: boolean;
	    size: number;
	    modTimeMs: number;
	
	    static createFrom(source: any = {}) {
	        return new EditorFileInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.exists = source["exists"];
	        this.isDir = source["isDir"];
	        this.size = source["size"];
	        this.modTimeMs = source["modTimeMs"];
	    }
	}
	export class EditorMergeSession {
	    originalPath: string;
	    mineDraftId: string;
	    diskDraftId: string;
	    conflictDraftId: string;
	    createdAt: number;
	
	    static createFrom(source: any = {}) {
	        return new EditorMergeSession(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.originalPath = source["originalPath"];
	        this.mineDraftId = source["mineDraftId"];
	        this.diskDraftId = source["diskDraftId"];
	        this.conflictDraftId = source["conflictDraftId"];
	        this.createdAt = source["createdAt"];
	    }
	}
	
	export class EditorState {
	    fileModeByPath?: Record<string, string>;
	    mergeSessionsByTabId?: Record<string, EditorMergeSession>;
	
	    static createFrom(source: any = {}) {
	        return new EditorState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.fileModeByPath = source["fileModeByPath"];
	        this.mergeSessionsByTabId = this.convertValues(source["mergeSessionsByTabId"], EditorMergeSession, true);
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
	export class ExternalSourceSuggestion {
	    value: string;
	    label: string;
	
	    static createFrom(source: any = {}) {
	        return new ExternalSourceSuggestion(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.value = source["value"];
	        this.label = source["label"];
	    }
	}
	
	export class LLMCatalogResponse {
	    document: llmcatalog.Document;
	    fetched_at?: string;
	    age_seconds: number;
	    from_cache: boolean;
	    stale: boolean;
	    refreshing: boolean;
	    reason_code?: string;
	
	    static createFrom(source: any = {}) {
	        return new LLMCatalogResponse(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.document = this.convertValues(source["document"], llmcatalog.Document);
	        this.fetched_at = source["fetched_at"];
	        this.age_seconds = source["age_seconds"];
	        this.from_cache = source["from_cache"];
	        this.stale = source["stale"];
	        this.refreshing = source["refreshing"];
	        this.reason_code = source["reason_code"];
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
	export class MCPServerAuthInfo {
	    hasAuth: boolean;
	    authType: string;
	
	    static createFrom(source: any = {}) {
	        return new MCPServerAuthInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.hasAuth = source["hasAuth"];
	        this.authType = source["authType"];
	    }
	}
	export class TimelineWindowResume {
	    storageIncarnation: string;
	    mode: string;
	    beforeCursor: string;
	    afterCursor: string;
	    retainedItemIds: string[];
	
	    static createFrom(source: any = {}) {
	        return new TimelineWindowResume(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.storageIncarnation = source["storageIncarnation"];
	        this.mode = source["mode"];
	        this.beforeCursor = source["beforeCursor"];
	        this.afterCursor = source["afterCursor"];
	        this.retainedItemIds = source["retainedItemIds"];
	    }
	}
	export class OpenTimelineRequest {
	    conversationId: string;
	    scopeParentId?: string;
	    surfaceId: string;
	    resume?: TimelineWindowResume;
	    cursor: string;
	    anchor: string;
	    anchorItemId: string;
	    direction: string;
	    limit: number;
	
	    static createFrom(source: any = {}) {
	        return new OpenTimelineRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.conversationId = source["conversationId"];
	        this.scopeParentId = source["scopeParentId"];
	        this.surfaceId = source["surfaceId"];
	        this.resume = this.convertValues(source["resume"], TimelineWindowResume);
	        this.cursor = source["cursor"];
	        this.anchor = source["anchor"];
	        this.anchorItemId = source["anchorItemId"];
	        this.direction = source["direction"];
	        this.limit = source["limit"];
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
	export class TimelineWindowPosition {
	    cursor: string;
	    anchor: string;
	    anchorItemId: string;
	    direction: string;
	    limit: number;
	
	    static createFrom(source: any = {}) {
	        return new TimelineWindowPosition(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.cursor = source["cursor"];
	        this.anchor = source["anchor"];
	        this.anchorItemId = source["anchorItemId"];
	        this.direction = source["direction"];
	        this.limit = source["limit"];
	    }
	}
	export class RefreshTimelineRequest {
	    windowRevision: string;
	    position?: TimelineWindowPosition;
	
	    static createFrom(source: any = {}) {
	        return new RefreshTimelineRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.windowRevision = source["windowRevision"];
	        this.position = this.convertValues(source["position"], TimelineWindowPosition);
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
	export class ReplayTimelineRequest {
	    epoch: string;
	    windowRevision: string;
	    afterSequence: string;
	
	    static createFrom(source: any = {}) {
	        return new ReplayTimelineRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.epoch = source["epoch"];
	        this.windowRevision = source["windowRevision"];
	        this.afterSequence = source["afterSequence"];
	    }
	}
	export class RuntimeToolCatalogEntry {
	    id: string;
	    userId?: string;
	    mcpServerId?: string;
	    name: string;
	    displayName: string;
	    description?: string;
	    origin: string;
	    category?: string;
	    class?: string;
	    package?: string;
	    risk?: string;
	    schema?: number[];
	    schemaHash?: string;
	    schemaBytes?: number;
	    tags?: string[];
	    availabilityStatus: string;
	    availabilityReason?: string;
	    // Go type: time
	    lastSeenAt?: any;
	    // Go type: time
	    lastAvailableAt?: any;
	    // Go type: time
	    lastUnavailableAt?: any;
	    // Go type: time
	    lastTestedAt?: any;
	    lastTestStatus?: string;
	    lastTestError?: string;
	    // Go type: time
	    createdAt: any;
	    // Go type: time
	    updatedAt: any;
	
	    static createFrom(source: any = {}) {
	        return new RuntimeToolCatalogEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.userId = source["userId"];
	        this.mcpServerId = source["mcpServerId"];
	        this.name = source["name"];
	        this.displayName = source["displayName"];
	        this.description = source["description"];
	        this.origin = source["origin"];
	        this.category = source["category"];
	        this.class = source["class"];
	        this.package = source["package"];
	        this.risk = source["risk"];
	        this.schema = source["schema"];
	        this.schemaHash = source["schemaHash"];
	        this.schemaBytes = source["schemaBytes"];
	        this.tags = source["tags"];
	        this.availabilityStatus = source["availabilityStatus"];
	        this.availabilityReason = source["availabilityReason"];
	        this.lastSeenAt = this.convertValues(source["lastSeenAt"], null);
	        this.lastAvailableAt = this.convertValues(source["lastAvailableAt"], null);
	        this.lastUnavailableAt = this.convertValues(source["lastUnavailableAt"], null);
	        this.lastTestedAt = this.convertValues(source["lastTestedAt"], null);
	        this.lastTestStatus = source["lastTestStatus"];
	        this.lastTestError = source["lastTestError"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	        this.updatedAt = this.convertValues(source["updatedAt"], null);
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
	export class RuntimeToolCatalogFilter {
	    origin?: string;
	    mcpServerId?: string;
	    category?: string;
	    class?: string;
	    package?: string;
	    risk?: string;
	    availabilityStatus?: string;
	    includeUnavailable?: boolean;
	    limit?: number;
	    offset?: number;
	
	    static createFrom(source: any = {}) {
	        return new RuntimeToolCatalogFilter(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.origin = source["origin"];
	        this.mcpServerId = source["mcpServerId"];
	        this.category = source["category"];
	        this.class = source["class"];
	        this.package = source["package"];
	        this.risk = source["risk"];
	        this.availabilityStatus = source["availabilityStatus"];
	        this.includeUnavailable = source["includeUnavailable"];
	        this.limit = source["limit"];
	        this.offset = source["offset"];
	    }
	}
	export class SignalAPIStatus {
	    versions: string[];
	    build: number;
	    mode: string;
	    version: string;
	    capabilities: Record<string, Array<string>>;
	
	    static createFrom(source: any = {}) {
	        return new SignalAPIStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.versions = source["versions"];
	        this.build = source["build"];
	        this.mode = source["mode"];
	        this.version = source["version"];
	        this.capabilities = source["capabilities"];
	    }
	}
	export class SkillCreateRequest {
	    name: string;
	    version: string;
	    description: string;
	    displayName?: string;
	    author?: string;
	    authorEmail?: string;
	    authorUrl?: string;
	    license?: string;
	    repository?: string;
	    homepage?: string;
	    keywords?: string[];
	    category?: string;
	    subcategory?: string;
	    type?: string;
	    difficulty?: string;
	    audience?: string[];
	    minVersion?: string;
	    maxVersion?: string;
	    platforms?: string[];
	    languages?: string[];
	    frameworks?: string[];
	    disableModelInvocation?: boolean;
	    userInvocable?: boolean;
	    argumentHint?: string;
	    context?: string;
	    agent?: string;
	    model?: string;
	    // Go type: skills
	    filesystem?: any;
	    // Go type: skills
	    network?: any;
	    // Go type: skills
	    tools?: any;
	    // Go type: skills
	    input?: any;
	    // Go type: skills
	    output?: any;
	    // Go type: skills
	    behavior?: any;
	    // Go type: skills
	    triggers?: any;
	    hooks?: any;
	    // Go type: skills
	    dependencies?: any;
	    // Go type: skills
	    mcp?: any;
	    content: string;
	
	    static createFrom(source: any = {}) {
	        return new SkillCreateRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.version = source["version"];
	        this.description = source["description"];
	        this.displayName = source["displayName"];
	        this.author = source["author"];
	        this.authorEmail = source["authorEmail"];
	        this.authorUrl = source["authorUrl"];
	        this.license = source["license"];
	        this.repository = source["repository"];
	        this.homepage = source["homepage"];
	        this.keywords = source["keywords"];
	        this.category = source["category"];
	        this.subcategory = source["subcategory"];
	        this.type = source["type"];
	        this.difficulty = source["difficulty"];
	        this.audience = source["audience"];
	        this.minVersion = source["minVersion"];
	        this.maxVersion = source["maxVersion"];
	        this.platforms = source["platforms"];
	        this.languages = source["languages"];
	        this.frameworks = source["frameworks"];
	        this.disableModelInvocation = source["disableModelInvocation"];
	        this.userInvocable = source["userInvocable"];
	        this.argumentHint = source["argumentHint"];
	        this.context = source["context"];
	        this.agent = source["agent"];
	        this.model = source["model"];
	        this.filesystem = this.convertValues(source["filesystem"], null);
	        this.network = this.convertValues(source["network"], null);
	        this.tools = this.convertValues(source["tools"], null);
	        this.input = this.convertValues(source["input"], null);
	        this.output = this.convertValues(source["output"], null);
	        this.behavior = this.convertValues(source["behavior"], null);
	        this.triggers = this.convertValues(source["triggers"], null);
	        this.hooks = source["hooks"];
	        this.dependencies = this.convertValues(source["dependencies"], null);
	        this.mcp = this.convertValues(source["mcp"], null);
	        this.content = source["content"];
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
	export class SubscribedTimelineSnapshot {
	    conversationId: string;
	    scopeParentId?: string;
	    retainedItemIds: string[];
	    retentionBlocked: boolean;
	    mode: string;
	    windowId: string;
	    windowRevision: string;
	    storageIncarnation: string;
	    epoch: string;
	    sequence: string;
	    items: CanonicalItem[];
	    orderedItemIds: string[];
	    totalCount: number;
	    startIndex: number;
	    endIndex: number;
	    hasBefore: boolean;
	    hasAfter: boolean;
	    beforeCursor: string;
	    afterCursor: string;
	
	    static createFrom(source: any = {}) {
	        return new SubscribedTimelineSnapshot(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.conversationId = source["conversationId"];
	        this.scopeParentId = source["scopeParentId"];
	        this.retainedItemIds = source["retainedItemIds"];
	        this.retentionBlocked = source["retentionBlocked"];
	        this.mode = source["mode"];
	        this.windowId = source["windowId"];
	        this.windowRevision = source["windowRevision"];
	        this.storageIncarnation = source["storageIncarnation"];
	        this.epoch = source["epoch"];
	        this.sequence = source["sequence"];
	        this.items = this.convertValues(source["items"], CanonicalItem);
	        this.orderedItemIds = source["orderedItemIds"];
	        this.totalCount = source["totalCount"];
	        this.startIndex = source["startIndex"];
	        this.endIndex = source["endIndex"];
	        this.hasBefore = source["hasBefore"];
	        this.hasAfter = source["hasAfter"];
	        this.beforeCursor = source["beforeCursor"];
	        this.afterCursor = source["afterCursor"];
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
	export class SynthesisResultInfo {
	    audioBase64: string;
	    format: string;
	    provider: string;
	
	    static createFrom(source: any = {}) {
	        return new SynthesisResultInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.audioBase64 = source["audioBase64"];
	        this.format = source["format"];
	        this.provider = source["provider"];
	    }
	}
	export class TestLLMProviderRequest {
	    credential?: CredentialInput;
	    auth_mode?: string;
	    api_format?: string;
	    type: string;
	    base_url: string;
	    api_key?: string;
	    provider_id?: string;
	    insecure_http_authorized_url?: string;
	
	    static createFrom(source: any = {}) {
	        return new TestLLMProviderRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.credential = this.convertValues(source["credential"], CredentialInput);
	        this.auth_mode = source["auth_mode"];
	        this.api_format = source["api_format"];
	        this.type = source["type"];
	        this.base_url = source["base_url"];
	        this.api_key = source["api_key"];
	        this.provider_id = source["provider_id"];
	        this.insecure_http_authorized_url = source["insecure_http_authorized_url"];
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
	export class TimelineRecoveryChunk {
	    iteration: number;
	    generation: string;
	    part: number;
	    kind: string;
	    byteOffset: number;
	    text: string;
	
	    static createFrom(source: any = {}) {
	        return new TimelineRecoveryChunk(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.iteration = source["iteration"];
	        this.generation = source["generation"];
	        this.part = source["part"];
	        this.kind = source["kind"];
	        this.byteOffset = source["byteOffset"];
	        this.text = source["text"];
	    }
	}
	export class TimelineRecoveryItemRequest {
	    reference: TimelineRecoveryReference;
	    itemId: string;
	    epoch: string;
	    revision: string;
	
	    static createFrom(source: any = {}) {
	        return new TimelineRecoveryItemRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.reference = this.convertValues(source["reference"], TimelineRecoveryReference);
	        this.itemId = source["itemId"];
	        this.epoch = source["epoch"];
	        this.revision = source["revision"];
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
	export class TimelineRecoveryItemReservation {
	    conversationId: string;
	    identity: TimelineRecoveryItemRequest;
	
	    static createFrom(source: any = {}) {
	        return new TimelineRecoveryItemReservation(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.conversationId = source["conversationId"];
	        this.identity = this.convertValues(source["identity"], TimelineRecoveryItemRequest);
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
	export class TimelineRecoveryPage {
	    conversationId: string;
	    reference: TimelineRecoveryReference;
	    found: boolean;
	    contentVersion: string;
	    chunks: TimelineRecoveryChunk[];
	    nextCursor: string;
	
	    static createFrom(source: any = {}) {
	        return new TimelineRecoveryPage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.conversationId = source["conversationId"];
	        this.reference = this.convertValues(source["reference"], TimelineRecoveryReference);
	        this.found = source["found"];
	        this.contentVersion = source["contentVersion"];
	        this.chunks = this.convertValues(source["chunks"], TimelineRecoveryChunk);
	        this.nextCursor = source["nextCursor"];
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
	export class TimelineRecoveryPageRequest {
	    reference: TimelineRecoveryReference;
	    cursor: string;
	
	    static createFrom(source: any = {}) {
	        return new TimelineRecoveryPageRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.reference = this.convertValues(source["reference"], TimelineRecoveryReference);
	        this.cursor = source["cursor"];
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
	
	export class TimelineRecoveryReservation {
	    conversationId: string;
	    reference: TimelineRecoveryReference;
	    contentVersion: string;
	
	    static createFrom(source: any = {}) {
	        return new TimelineRecoveryReservation(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.conversationId = source["conversationId"];
	        this.reference = this.convertValues(source["reference"], TimelineRecoveryReference);
	        this.contentVersion = source["contentVersion"];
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
	export class TimelineRecoveryReservationRequest {
	    reference: TimelineRecoveryReference;
	    contentVersion: string;
	
	    static createFrom(source: any = {}) {
	        return new TimelineRecoveryReservationRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.reference = this.convertValues(source["reference"], TimelineRecoveryReference);
	        this.contentVersion = source["contentVersion"];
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
	export class TimelineRecoveryStatus {
	    conversationId: string;
	    reference: TimelineRecoveryReference;
	    state: string;
	
	    static createFrom(source: any = {}) {
	        return new TimelineRecoveryStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.conversationId = source["conversationId"];
	        this.reference = this.convertValues(source["reference"], TimelineRecoveryReference);
	        this.state = source["state"];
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
	export class TimelineWindowMetadata {
	    retainedItemIds: string[];
	    retentionBlocked: boolean;
	    totalCount: number;
	    startIndex: number;
	    endIndex: number;
	    hasBefore: boolean;
	    hasAfter: boolean;
	    beforeCursor: string;
	    afterCursor: string;
	
	    static createFrom(source: any = {}) {
	        return new TimelineWindowMetadata(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.retainedItemIds = source["retainedItemIds"];
	        this.retentionBlocked = source["retentionBlocked"];
	        this.totalCount = source["totalCount"];
	        this.startIndex = source["startIndex"];
	        this.endIndex = source["endIndex"];
	        this.hasBefore = source["hasBefore"];
	        this.hasAfter = source["hasAfter"];
	        this.beforeCursor = source["beforeCursor"];
	        this.afterCursor = source["afterCursor"];
	    }
	}
	export class TimelineWindowSplice {
	    index: number;
	    deleteCount: number;
	    insertIds: string[];
	
	    static createFrom(source: any = {}) {
	        return new TimelineWindowSplice(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.index = source["index"];
	        this.deleteCount = source["deleteCount"];
	        this.insertIds = source["insertIds"];
	    }
	}
	export class TimelineWindowPatch {
	    windowId: string;
	    previousRevision: string;
	    revision: string;
	    splices?: TimelineWindowSplice[];
	    items?: CanonicalItem[];
	    metadata?: TimelineWindowMetadata;
	    syncRequired?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new TimelineWindowPatch(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.windowId = source["windowId"];
	        this.previousRevision = source["previousRevision"];
	        this.revision = source["revision"];
	        this.splices = this.convertValues(source["splices"], TimelineWindowSplice);
	        this.items = this.convertValues(source["items"], CanonicalItem);
	        this.metadata = this.convertValues(source["metadata"], TimelineWindowMetadata);
	        this.syncRequired = source["syncRequired"];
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
	export class TimelineUpdate {
	    conversationId: string;
	    epoch: string;
	    sequence: string;
	    operations: CanonicalOperation[];
	    windowPatches: TimelineWindowPatch[];
	
	    static createFrom(source: any = {}) {
	        return new TimelineUpdate(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.conversationId = source["conversationId"];
	        this.epoch = source["epoch"];
	        this.sequence = source["sequence"];
	        this.operations = this.convertValues(source["operations"], CanonicalOperation);
	        this.windowPatches = this.convertValues(source["windowPatches"], TimelineWindowPatch);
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
	export class TimelineReplay {
	    conversationId: string;
	    windowId: string;
	    syncRequired: boolean;
	    updates: TimelineUpdate[];
	
	    static createFrom(source: any = {}) {
	        return new TimelineReplay(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.conversationId = source["conversationId"];
	        this.windowId = source["windowId"];
	        this.syncRequired = source["syncRequired"];
	        this.updates = this.convertValues(source["updates"], TimelineUpdate);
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
	export class TimelineRetentionReceipt {
	    windowId: string;
	    epoch: string;
	    windowRevision: string;
	
	    static createFrom(source: any = {}) {
	        return new TimelineRetentionReceipt(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.windowId = source["windowId"];
	        this.epoch = source["epoch"];
	        this.windowRevision = source["windowRevision"];
	    }
	}
	export class TimelineRetentionRequest {
	    epoch: string;
	    windowRevision: string;
	    itemIds: string[];
	
	    static createFrom(source: any = {}) {
	        return new TimelineRetentionRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.epoch = source["epoch"];
	        this.windowRevision = source["windowRevision"];
	        this.itemIds = source["itemIds"];
	    }
	}
	
	
	export class TimelineWindowNavigation {
	    mode: string;
	    epoch: string;
	    windowRevision: string;
	    cursor: string;
	    anchor: string;
	    anchorItemId: string;
	    direction: string;
	    limit: number;
	
	    static createFrom(source: any = {}) {
	        return new TimelineWindowNavigation(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.epoch = source["epoch"];
	        this.windowRevision = source["windowRevision"];
	        this.cursor = source["cursor"];
	        this.anchor = source["anchor"];
	        this.anchorItemId = source["anchorItemId"];
	        this.direction = source["direction"];
	        this.limit = source["limit"];
	    }
	}
	
	
	
	
	export class ToolUsageBreakdown {
	    toolName: string;
	    callCount: number;
	    totalPromptTokens: number;
	    totalCompletionTokens: number;
	    totalTokens: number;
	
	    static createFrom(source: any = {}) {
	        return new ToolUsageBreakdown(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.toolName = source["toolName"];
	        this.callCount = source["callCount"];
	        this.totalPromptTokens = source["totalPromptTokens"];
	        this.totalCompletionTokens = source["totalCompletionTokens"];
	        this.totalTokens = source["totalTokens"];
	    }
	}
	export class TokenStats {
	    conversationId: string;
	    promptTokens: number;
	    completionTokens: number;
	    totalTokens: number;
	    cacheReadTokens: number;
	    cacheWriteTokens: number;
	    cacheMissTokens: number;
	    cacheHitRate: number;
	    cacheTokensReported: boolean;
	    promptCacheEnabled?: boolean;
	    messageCount: number;
	    modelCallCount: number;
	    model: string;
	    mostUsedModel: string;
	    contextTokens: number;
	    contextUsage: number;
	    contextLimit: number;
	    isNearLimit: boolean;
	    isCritical: boolean;
	    systemPromptEstimatedTokens: number;
	    summaryTokens: number;
	    messagesInContextCount: number;
	    messagesInContextTokens: number;
	    messagesOutOfContextCount: number;
	    messagesOutOfContextTokens: number;
	    toolsUsedCount: number;
	    toolBreakdown: ToolUsageBreakdown[];
	
	    static createFrom(source: any = {}) {
	        return new TokenStats(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.conversationId = source["conversationId"];
	        this.promptTokens = source["promptTokens"];
	        this.completionTokens = source["completionTokens"];
	        this.totalTokens = source["totalTokens"];
	        this.cacheReadTokens = source["cacheReadTokens"];
	        this.cacheWriteTokens = source["cacheWriteTokens"];
	        this.cacheMissTokens = source["cacheMissTokens"];
	        this.cacheHitRate = source["cacheHitRate"];
	        this.cacheTokensReported = source["cacheTokensReported"];
	        this.promptCacheEnabled = source["promptCacheEnabled"];
	        this.messageCount = source["messageCount"];
	        this.modelCallCount = source["modelCallCount"];
	        this.model = source["model"];
	        this.mostUsedModel = source["mostUsedModel"];
	        this.contextTokens = source["contextTokens"];
	        this.contextUsage = source["contextUsage"];
	        this.contextLimit = source["contextLimit"];
	        this.isNearLimit = source["isNearLimit"];
	        this.isCritical = source["isCritical"];
	        this.systemPromptEstimatedTokens = source["systemPromptEstimatedTokens"];
	        this.summaryTokens = source["summaryTokens"];
	        this.messagesInContextCount = source["messagesInContextCount"];
	        this.messagesInContextTokens = source["messagesInContextTokens"];
	        this.messagesOutOfContextCount = source["messagesOutOfContextCount"];
	        this.messagesOutOfContextTokens = source["messagesOutOfContextTokens"];
	        this.toolsUsedCount = source["toolsUsedCount"];
	        this.toolBreakdown = this.convertValues(source["toolBreakdown"], ToolUsageBreakdown);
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
	export class ToolInfo {
	    name: string;
	    display_name: string;
	    description: string;
	    source_type: string;
	    source_label: string;
	    package?: string;
	    opt_in: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ToolInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.display_name = source["display_name"];
	        this.description = source["description"];
	        this.source_type = source["source_type"];
	        this.source_label = source["source_label"];
	        this.package = source["package"];
	        this.opt_in = source["opt_in"];
	    }
	}
	
	
	export class UpdateLLMProviderRequest {
	    credential?: CredentialInput;
	    auth_mode?: string;
	    name?: string;
	    type?: string;
	    base_url?: string;
	    api_key?: string;
	    stream_idle_timeout_seconds?: number;
	    default_model?: string;
	    api_format?: string;
	    server_profile_id?: string;
	    model_aliases?: Record<string, string>;
	    insecure_http_authorized_url?: string;
	    reasoning_content_mode?: string;
	    acp_command?: string;
	    acp_args?: string[];
	    acp_agent_id?: string;
	    acp_credential_env?: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new UpdateLLMProviderRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.credential = this.convertValues(source["credential"], CredentialInput);
	        this.auth_mode = source["auth_mode"];
	        this.name = source["name"];
	        this.type = source["type"];
	        this.base_url = source["base_url"];
	        this.api_key = source["api_key"];
	        this.stream_idle_timeout_seconds = source["stream_idle_timeout_seconds"];
	        this.default_model = source["default_model"];
	        this.api_format = source["api_format"];
	        this.server_profile_id = source["server_profile_id"];
	        this.model_aliases = source["model_aliases"];
	        this.insecure_http_authorized_url = source["insecure_http_authorized_url"];
	        this.reasoning_content_mode = source["reasoning_content_mode"];
	        this.acp_command = source["acp_command"];
	        this.acp_args = source["acp_args"];
	        this.acp_agent_id = source["acp_agent_id"];
	        this.acp_credential_env = source["acp_credential_env"];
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

export namespace app {
	
	export class AuthStatus {
	    vaultConfigured: boolean;
	    vaultUnlocked: boolean;
	    hasUsers: boolean;
	
	    static createFrom(source: any = {}) {
	        return new AuthStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.vaultConfigured = source["vaultConfigured"];
	        this.vaultUnlocked = source["vaultUnlocked"];
	        this.hasUsers = source["hasUsers"];
	    }
	}
	export class AuthUser {
	    userId: string;
	    sessionId: string;
	    role: string;
	
	    static createFrom(source: any = {}) {
	        return new AuthUser(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.userId = source["userId"];
	        this.sessionId = source["sessionId"];
	        this.role = source["role"];
	    }
	}
	export class ChatEditorCommandPlan {
	    tabId: string;
	    draftId?: string;
	    filePath?: string;
	
	    static createFrom(source: any = {}) {
	        return new ChatEditorCommandPlan(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.tabId = source["tabId"];
	        this.draftId = source["draftId"];
	        this.filePath = source["filePath"];
	    }
	}
	export class ChatEditorCommandTarget {
	    workspace?: workspace.Workspace;
	    tabId: string;
	    draftId?: string;
	    filePath?: string;
	
	    static createFrom(source: any = {}) {
	        return new ChatEditorCommandTarget(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.workspace = this.convertValues(source["workspace"], workspace.Workspace);
	        this.tabId = source["tabId"];
	        this.draftId = source["draftId"];
	        this.filePath = source["filePath"];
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
	export class CommandBindingEdit {
	    id: string;
	    layerId: string;
	    commandId: string;
	    triggerType: string;
	    triggerSpec: string;
	    enabled: boolean;
	
	    static createFrom(source: any = {}) {
	        return new CommandBindingEdit(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.layerId = source["layerId"];
	        this.commandId = source["commandId"];
	        this.triggerType = source["triggerType"];
	        this.triggerSpec = source["triggerSpec"];
	        this.enabled = source["enabled"];
	    }
	}
	export class CommandWorkspaceMetadata {
	    id: string;
	    name: string;
	    tab_count: number;
	    is_active: boolean;
	
	    static createFrom(source: any = {}) {
	        return new CommandWorkspaceMetadata(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.tab_count = source["tab_count"];
	        this.is_active = source["is_active"];
	    }
	}
	export class CommandOutput {
	    kind: string;
	    workspaces: CommandWorkspaceMetadata[];
	
	    static createFrom(source: any = {}) {
	        return new CommandOutput(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.kind = source["kind"];
	        this.workspaces = this.convertValues(source["workspaces"], CommandWorkspaceMetadata);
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
	export class CommandExecutionResult {
	    invocationId: string;
	    status: string;
	    resultSummary?: string;
	    errorCode?: string;
	    output?: CommandOutput;
	
	    static createFrom(source: any = {}) {
	        return new CommandExecutionResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.invocationId = source["invocationId"];
	        this.status = source["status"];
	        this.resultSummary = source["resultSummary"];
	        this.errorCode = source["errorCode"];
	        this.output = this.convertValues(source["output"], CommandOutput);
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
	export class CommandLayerEdit {
	    id: string;
	    name: string;
	    description: string;
	    enabled: boolean;
	
	    static createFrom(source: any = {}) {
	        return new CommandLayerEdit(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.enabled = source["enabled"];
	    }
	}
	
	export class CommandPageMutationRequest {
	    targetId: string;
	    expectedFingerprint: string;
	    title: string;
	    description: string;
	    profile?: profiles.Profile;
	
	    static createFrom(source: any = {}) {
	        return new CommandPageMutationRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.targetId = source["targetId"];
	        this.expectedFingerprint = source["expectedFingerprint"];
	        this.title = source["title"];
	        this.description = source["description"];
	        this.profile = this.convertValues(source["profile"], profiles.Profile);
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
	export class CommandPageMutationResult {
	    id: string;
	    title: string;
	
	    static createFrom(source: any = {}) {
	        return new CommandPageMutationResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.title = source["title"];
	    }
	}
	export class CommandProfileTarget {
	    profile?: profiles.Profile;
	    fingerprint: string;
	
	    static createFrom(source: any = {}) {
	        return new CommandProfileTarget(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.profile = this.convertValues(source["profile"], profiles.Profile);
	        this.fingerprint = source["fingerprint"];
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
	export class CommandSettingsAdjustment {
	    deltaId: string;
	    status: string;
	    currentDefaultVersion: string;
	    reason: string;
	
	    static createFrom(source: any = {}) {
	        return new CommandSettingsAdjustment(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.deltaId = source["deltaId"];
	        this.status = source["status"];
	        this.currentDefaultVersion = source["currentDefaultVersion"];
	        this.reason = source["reason"];
	    }
	}
	export class CommandSettingsConditionClause {
	    field: string;
	    op: string;
	    value: any;
	
	    static createFrom(source: any = {}) {
	        return new CommandSettingsConditionClause(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.field = source["field"];
	        this.op = source["op"];
	        this.value = source["value"];
	    }
	}
	export class CommandSettingsCondition {
	    version: number;
	    clauses: CommandSettingsConditionClause[];
	
	    static createFrom(source: any = {}) {
	        return new CommandSettingsCondition(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.clauses = this.convertValues(source["clauses"], CommandSettingsConditionClause);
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
	export class CommandSettingsBinding {
	    id: string;
	    layerId: string;
	    workspaceId?: string;
	    commandId: string;
	    triggerType: string;
	    triggerSpec: string;
	    enabled: boolean;
	    persistedEnabled: boolean;
	    suppressed: boolean;
	    customized: boolean;
	    readOnly: boolean;
	    inherited?: boolean;
	    defaultId: string;
	    reviewStatus: string;
	    arguments?: Record<string, any>;
	    presentation?: Record<string, any>;
	    condition: CommandSettingsCondition;
	    effect?: string;
	    resolutionPriority: number;
	    replacesDefaultVersion?: string;
	    replacesDefaultFingerprint?: string;
	    currentDefaultVersion?: string;
	    currentDefaultFingerprint?: string;
	
	    static createFrom(source: any = {}) {
	        return new CommandSettingsBinding(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.layerId = source["layerId"];
	        this.workspaceId = source["workspaceId"];
	        this.commandId = source["commandId"];
	        this.triggerType = source["triggerType"];
	        this.triggerSpec = source["triggerSpec"];
	        this.enabled = source["enabled"];
	        this.persistedEnabled = source["persistedEnabled"];
	        this.suppressed = source["suppressed"];
	        this.customized = source["customized"];
	        this.readOnly = source["readOnly"];
	        this.inherited = source["inherited"];
	        this.defaultId = source["defaultId"];
	        this.reviewStatus = source["reviewStatus"];
	        this.arguments = source["arguments"];
	        this.presentation = source["presentation"];
	        this.condition = this.convertValues(source["condition"], CommandSettingsCondition);
	        this.effect = source["effect"];
	        this.resolutionPriority = source["resolutionPriority"];
	        this.replacesDefaultVersion = source["replacesDefaultVersion"];
	        this.replacesDefaultFingerprint = source["replacesDefaultFingerprint"];
	        this.currentDefaultVersion = source["currentDefaultVersion"];
	        this.currentDefaultFingerprint = source["currentDefaultFingerprint"];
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
	export class CommandSettingsBindingInput {
	    id?: string;
	    layerId: string;
	    commandId?: string;
	    triggerType: string;
	    triggerSpec: string;
	    arguments?: Record<string, any>;
	    condition?: CommandSettingsCondition;
	    effect: string;
	    enabled: boolean;
	    resolutionPriority: number;
	    replacesDefaultId?: string;
	    replacesDefaultVersion?: string;
	    replacesDefaultFingerprint?: string;
	    presentation?: Record<string, any>;
	
	    static createFrom(source: any = {}) {
	        return new CommandSettingsBindingInput(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.layerId = source["layerId"];
	        this.commandId = source["commandId"];
	        this.triggerType = source["triggerType"];
	        this.triggerSpec = source["triggerSpec"];
	        this.arguments = source["arguments"];
	        this.condition = this.convertValues(source["condition"], CommandSettingsCondition);
	        this.effect = source["effect"];
	        this.enabled = source["enabled"];
	        this.resolutionPriority = source["resolutionPriority"];
	        this.replacesDefaultId = source["replacesDefaultId"];
	        this.replacesDefaultVersion = source["replacesDefaultVersion"];
	        this.replacesDefaultFingerprint = source["replacesDefaultFingerprint"];
	        this.presentation = source["presentation"];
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
	export class CommandSettingsCommand {
	    id: string;
	    name: string;
	    description: string;
	    allowedSources: string[];
	
	    static createFrom(source: any = {}) {
	        return new CommandSettingsCommand(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.allowedSources = source["allowedSources"];
	    }
	}
	
	
	export class CommandSettingsDefaultRef {
	    id: string;
	    version: string;
	    fingerprint: string;
	
	    static createFrom(source: any = {}) {
	        return new CommandSettingsDefaultRef(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.version = source["version"];
	        this.fingerprint = source["fingerprint"];
	    }
	}
	export class CommandSettingsDefaultInput {
	    bindingId: string;
	    default: CommandSettingsDefaultRef;
	    condition?: CommandSettingsCondition;
	
	    static createFrom(source: any = {}) {
	        return new CommandSettingsDefaultInput(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.bindingId = source["bindingId"];
	        this.default = this.convertValues(source["default"], CommandSettingsDefaultRef);
	        this.condition = this.convertValues(source["condition"], CommandSettingsCondition);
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
	
	export class CommandSettingsDiagnostic {
	    code: string;
	    severity: string;
	    resourceId?: string;
	    resourceIds?: string[];
	    trigger?: string;
	    message: string;
	
	    static createFrom(source: any = {}) {
	        return new CommandSettingsDiagnostic(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.code = source["code"];
	        this.severity = source["severity"];
	        this.resourceId = source["resourceId"];
	        this.resourceIds = source["resourceIds"];
	        this.trigger = source["trigger"];
	        this.message = source["message"];
	    }
	}
	export class CommandSettingsLayer {
	    id: string;
	    name: string;
	    description: string;
	    builtin: boolean;
	    enabled: boolean;
	    active: boolean;
	    manualReady: boolean;
	    manualActive: boolean;
	    resolutionPriority: number;
	    workspaceId?: string;
	    activationModes?: string[];
	    activeKnown: boolean;
	
	    static createFrom(source: any = {}) {
	        return new CommandSettingsLayer(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.builtin = source["builtin"];
	        this.enabled = source["enabled"];
	        this.active = source["active"];
	        this.manualReady = source["manualReady"];
	        this.manualActive = source["manualActive"];
	        this.resolutionPriority = source["resolutionPriority"];
	        this.workspaceId = source["workspaceId"];
	        this.activationModes = source["activationModes"];
	        this.activeKnown = source["activeKnown"];
	    }
	}
	export class CommandSettingsLayerInput {
	    id?: string;
	    name: string;
	    description: string;
	    enabled: boolean;
	    resolutionPriority: number;
	
	    static createFrom(source: any = {}) {
	        return new CommandSettingsLayerInput(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.enabled = source["enabled"];
	        this.resolutionPriority = source["resolutionPriority"];
	    }
	}
	export class CommandSettingsMutation {
	    committed: boolean;
	    published: boolean;
	    id: string;
	
	    static createFrom(source: any = {}) {
	        return new CommandSettingsMutation(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.committed = source["committed"];
	        this.published = source["published"];
	        this.id = source["id"];
	    }
	}
	export class CommandSettingsRuleInput {
	    id?: string;
	    layerId: string;
	    mode: string;
	    condition?: CommandSettingsCondition;
	    lifecycle: string;
	    eventName?: string;
	    allowedInternalProducerTypes?: string;
	    enabled: boolean;
	
	    static createFrom(source: any = {}) {
	        return new CommandSettingsRuleInput(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.layerId = source["layerId"];
	        this.mode = source["mode"];
	        this.condition = this.convertValues(source["condition"], CommandSettingsCondition);
	        this.lifecycle = source["lifecycle"];
	        this.eventName = source["eventName"];
	        this.allowedInternalProducerTypes = source["allowedInternalProducerTypes"];
	        this.enabled = source["enabled"];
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
	export class CommandSettingsMutationRequest {
	    locale?: string;
	    scope: string;
	    operation: string;
	    id?: string;
	    layerRefKind?: string;
	    expectedRevision: number;
	    expectedFingerprint: string;
	    layer?: CommandSettingsLayerInput;
	    binding?: CommandSettingsBindingInput;
	    rule?: CommandSettingsRuleInput;
	    default?: CommandSettingsDefaultInput;
	
	    static createFrom(source: any = {}) {
	        return new CommandSettingsMutationRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.locale = source["locale"];
	        this.scope = source["scope"];
	        this.operation = source["operation"];
	        this.id = source["id"];
	        this.layerRefKind = source["layerRefKind"];
	        this.expectedRevision = source["expectedRevision"];
	        this.expectedFingerprint = source["expectedFingerprint"];
	        this.layer = this.convertValues(source["layer"], CommandSettingsLayerInput);
	        this.binding = this.convertValues(source["binding"], CommandSettingsBindingInput);
	        this.rule = this.convertValues(source["rule"], CommandSettingsRuleInput);
	        this.default = this.convertValues(source["default"], CommandSettingsDefaultInput);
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
	export class CommandSettingsRule {
	    manualActive: boolean;
	    manualExpiresAt?: number;
	    id: string;
	    layerId: string;
	    workspaceId?: string;
	    mode: string;
	    condition: CommandSettingsCondition;
	    lifecycle: string;
	    eventName?: string;
	    allowedInternalProducerTypes?: string;
	    enabled: boolean;
	    source: string;
	    reviewStatus: string;
	    grantGeneration?: number;
	    grantFingerprint?: string;
	
	    static createFrom(source: any = {}) {
	        return new CommandSettingsRule(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.manualActive = source["manualActive"];
	        this.manualExpiresAt = source["manualExpiresAt"];
	        this.id = source["id"];
	        this.layerId = source["layerId"];
	        this.workspaceId = source["workspaceId"];
	        this.mode = source["mode"];
	        this.condition = this.convertValues(source["condition"], CommandSettingsCondition);
	        this.lifecycle = source["lifecycle"];
	        this.eventName = source["eventName"];
	        this.allowedInternalProducerTypes = source["allowedInternalProducerTypes"];
	        this.enabled = source["enabled"];
	        this.source = source["source"];
	        this.reviewStatus = source["reviewStatus"];
	        this.grantGeneration = source["grantGeneration"];
	        this.grantFingerprint = source["grantFingerprint"];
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
	
	export class CommandSettingsSnapshot {
	    scope?: string;
	    revision?: number;
	    fingerprint?: string;
	    layers: CommandSettingsLayer[];
	    bindings: CommandSettingsBinding[];
	    rules?: CommandSettingsRule[];
	    diagnostics?: CommandSettingsDiagnostic[];
	    adjustments?: CommandSettingsAdjustment[];
	    commands: CommandSettingsCommand[];
	    keyboardOperational: boolean;
	
	    static createFrom(source: any = {}) {
	        return new CommandSettingsSnapshot(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.scope = source["scope"];
	        this.revision = source["revision"];
	        this.fingerprint = source["fingerprint"];
	        this.layers = this.convertValues(source["layers"], CommandSettingsLayer);
	        this.bindings = this.convertValues(source["bindings"], CommandSettingsBinding);
	        this.rules = this.convertValues(source["rules"], CommandSettingsRule);
	        this.diagnostics = this.convertValues(source["diagnostics"], CommandSettingsDiagnostic);
	        this.adjustments = this.convertValues(source["adjustments"], CommandSettingsAdjustment);
	        this.commands = this.convertValues(source["commands"], CommandSettingsCommand);
	        this.keyboardOperational = source["keyboardOperational"];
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
	export class CommandTaskListTarget {
	    taskList?: database.TaskList;
	    fingerprint: string;
	
	    static createFrom(source: any = {}) {
	        return new CommandTaskListTarget(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.taskList = this.convertValues(source["taskList"], database.TaskList);
	        this.fingerprint = source["fingerprint"];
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
	
	export class CreateAdminRequest {
	    username: string;
	    displayName: string;
	    password: string;
	
	    static createFrom(source: any = {}) {
	        return new CreateAdminRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.username = source["username"];
	        this.displayName = source["displayName"];
	        this.password = source["password"];
	    }
	}
	export class ExternalUICommandAck {
	    accepted: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ExternalUICommandAck(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.accepted = source["accepted"];
	    }
	}
	export class ExternalUICommandCompletion {
	    owner: commandbridge.Owner;
	    connectionId: string;
	    generation: string;
	    invocationId: string;
	    receiptId: string;
	    targetSnapshotId: string;
	    contextVersion: string;
	    outcome: string;
	
	    static createFrom(source: any = {}) {
	        return new ExternalUICommandCompletion(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.owner = this.convertValues(source["owner"], commandbridge.Owner);
	        this.connectionId = source["connectionId"];
	        this.generation = source["generation"];
	        this.invocationId = source["invocationId"];
	        this.receiptId = source["receiptId"];
	        this.targetSnapshotId = source["targetSnapshotId"];
	        this.contextVersion = source["contextVersion"];
	        this.outcome = source["outcome"];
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
	export class ExternalUICommandRequest {
	    owner: commandbridge.Owner;
	    connectionId: string;
	    generation: string;
	    invocationId: string;
	    targetSnapshotId: string;
	    contextVersion: string;
	
	    static createFrom(source: any = {}) {
	        return new ExternalUICommandRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.owner = this.convertValues(source["owner"], commandbridge.Owner);
	        this.connectionId = source["connectionId"];
	        this.generation = source["generation"];
	        this.invocationId = source["invocationId"];
	        this.targetSnapshotId = source["targetSnapshotId"];
	        this.contextVersion = source["contextVersion"];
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
	export class GlobalVoiceHandoff {
	    ticket: string;
	    invocationId: string;
	    commandId: string;
	    handoffId: string;
	    profile_slug: string;
	    trigger_type: string;
	    bring_to_front: boolean;
	
	    static createFrom(source: any = {}) {
	        return new GlobalVoiceHandoff(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ticket = source["ticket"];
	        this.invocationId = source["invocationId"];
	        this.commandId = source["commandId"];
	        this.handoffId = source["handoffId"];
	        this.profile_slug = source["profile_slug"];
	        this.trigger_type = source["trigger_type"];
	        this.bring_to_front = source["bring_to_front"];
	    }
	}
	export class LocalCommandShortcutStep {
	    code: string;
	    modifiers: string[];
	
	    static createFrom(source: any = {}) {
	        return new LocalCommandShortcutStep(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.code = source["code"];
	        this.modifiers = source["modifiers"];
	    }
	}
	export class LocalCommandShortcut {
	    version: number;
	    code: string;
	    modifiers: string[];
	    steps?: LocalCommandShortcutStep[];
	
	    static createFrom(source: any = {}) {
	        return new LocalCommandShortcut(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.code = source["code"];
	        this.modifiers = source["modifiers"];
	        this.steps = this.convertValues(source["steps"], LocalCommandShortcutStep);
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
	export class LocalCommandKeyboardBinding {
	    shortcut: LocalCommandShortcut;
	    commandId: string;
	    handler: string;
	    arguments?: Record<string, any>;
	
	    static createFrom(source: any = {}) {
	        return new LocalCommandKeyboardBinding(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.shortcut = this.convertValues(source["shortcut"], LocalCommandShortcut);
	        this.commandId = source["commandId"];
	        this.handler = source["handler"];
	        this.arguments = source["arguments"];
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
	export class LocalCommandKeyboardContext {
	    surfaceId: string;
	    surfaceType: string;
	    profile?: string;
	    appPage?: string;
	
	    static createFrom(source: any = {}) {
	        return new LocalCommandKeyboardContext(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.surfaceId = source["surfaceId"];
	        this.surfaceType = source["surfaceType"];
	        this.profile = source["profile"];
	        this.appPage = source["appPage"];
	    }
	}
	export class LocalCommandKeyboardContextualBinding {
	    fallbackToSequences?: boolean;
	    shortcut: LocalCommandShortcut;
	    bySurface: Record<string, LocalCommandKeyboardBinding>;
	    bySurfaceId?: Record<string, any>;
	    byProfile?: Record<string, LocalCommandKeyboardContextualBinding>;
	    byPage?: Record<string, LocalCommandKeyboardContextualBinding>;
	    sequenceFallbacks?: Record<string, any>;
	    fallback?: LocalCommandKeyboardBinding;
	
	    static createFrom(source: any = {}) {
	        return new LocalCommandKeyboardContextualBinding(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.fallbackToSequences = source["fallbackToSequences"];
	        this.shortcut = this.convertValues(source["shortcut"], LocalCommandShortcut);
	        this.bySurface = this.convertValues(source["bySurface"], LocalCommandKeyboardBinding, true);
	        this.bySurfaceId = source["bySurfaceId"];
	        this.byProfile = this.convertValues(source["byProfile"], LocalCommandKeyboardContextualBinding, true);
	        this.byPage = this.convertValues(source["byPage"], LocalCommandKeyboardContextualBinding, true);
	        this.sequenceFallbacks = source["sequenceFallbacks"];
	        this.fallback = this.convertValues(source["fallback"], LocalCommandKeyboardBinding);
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
	export class LocalCommandPaletteCondition {
	    commandId: string;
	    bySurface: Record<string, boolean>;
	    bySurfaceId?: Record<string, any>;
	    fallbackArguments?: Record<string, any>;
	    bySurfaceArguments?: Record<string, any>;
	    bySurfaceIdArguments?: Record<string, any>;
	    byProfile?: Record<string, LocalCommandPaletteCondition>;
	    byPage?: Record<string, LocalCommandPaletteCondition>;
	    fallback: boolean;
	
	    static createFrom(source: any = {}) {
	        return new LocalCommandPaletteCondition(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.commandId = source["commandId"];
	        this.bySurface = source["bySurface"];
	        this.bySurfaceId = source["bySurfaceId"];
	        this.fallbackArguments = source["fallbackArguments"];
	        this.bySurfaceArguments = source["bySurfaceArguments"];
	        this.bySurfaceIdArguments = source["bySurfaceIdArguments"];
	        this.byProfile = this.convertValues(source["byProfile"], LocalCommandPaletteCondition, true);
	        this.byPage = this.convertValues(source["byPage"], LocalCommandPaletteCondition, true);
	        this.fallback = source["fallback"];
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
	export class LocalCommandKeyboardMap {
	    validUntil?: number;
	    generation: string;
	    ownerId: string;
	    sessionId: string;
	    workspaceId: string;
	    bindings: LocalCommandKeyboardBinding[];
	    contextualBindings?: LocalCommandKeyboardContextualBinding[];
	    localPaletteCommands: string[];
	    localPaletteArguments?: Record<string, any>;
	    localPaletteConditions?: LocalCommandPaletteCondition[];
	    contextualPaletteConditions?: LocalCommandPaletteCondition[];
	
	    static createFrom(source: any = {}) {
	        return new LocalCommandKeyboardMap(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.validUntil = source["validUntil"];
	        this.generation = source["generation"];
	        this.ownerId = source["ownerId"];
	        this.sessionId = source["sessionId"];
	        this.workspaceId = source["workspaceId"];
	        this.bindings = this.convertValues(source["bindings"], LocalCommandKeyboardBinding);
	        this.contextualBindings = this.convertValues(source["contextualBindings"], LocalCommandKeyboardContextualBinding);
	        this.localPaletteCommands = source["localPaletteCommands"];
	        this.localPaletteArguments = source["localPaletteArguments"];
	        this.localPaletteConditions = this.convertValues(source["localPaletteConditions"], LocalCommandPaletteCondition);
	        this.contextualPaletteConditions = this.convertValues(source["contextualPaletteConditions"], LocalCommandPaletteCondition);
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
	
	
	
	export class LoginRequest {
	    username: string;
	    password: string;
	    clientLabel: string;
	
	    static createFrom(source: any = {}) {
	        return new LoginRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.username = source["username"];
	        this.password = source["password"];
	        this.clientLabel = source["clientLabel"];
	    }
	}
	export class LogoutRequest {
	    refreshToken: string;
	
	    static createFrom(source: any = {}) {
	        return new LogoutRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.refreshToken = source["refreshToken"];
	    }
	}
	export class RefreshRequest {
	    refreshToken: string;
	
	    static createFrom(source: any = {}) {
	        return new RefreshRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.refreshToken = source["refreshToken"];
	    }
	}
	export class RuntimeSubsystemFailure {
	    subsystem: string;
	
	    static createFrom(source: any = {}) {
	        return new RuntimeSubsystemFailure(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.subsystem = source["subsystem"];
	    }
	}
	export class RuntimePartialInitPayload {
	    subsystems: RuntimeSubsystemFailure[];
	
	    static createFrom(source: any = {}) {
	        return new RuntimePartialInitPayload(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.subsystems = this.convertValues(source["subsystems"], RuntimeSubsystemFailure);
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

export namespace authorization {
	
	export class LegacyOwnerOption {
	    id: string;
	    name: string;
	
	    static createFrom(source: any = {}) {
	        return new LegacyOwnerOption(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	    }
	}

}

export namespace channels {
	
	export class ChannelConfig {
	    id?: string;
	    credential_id?: string;
	    remove_bot_token?: boolean;
	    remove_app_token?: boolean;
	    enabled: boolean;
	    bot_token?: string;
	    bot_token_ref?: string;
	    app_token?: string;
	    app_token_ref?: string;
	    api_token?: string;
	    api_token_ref?: string;
	    account?: string;
	    api_url?: string;
	    profile?: string;
	    max_history?: number;
	    max_contacts?: number;
	    type?: string;
	    display_name?: string;
	    owner_user_id?: string;
	    conversations?: Record<string, string>;
	    reply_chat_ids?: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new ChannelConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.credential_id = source["credential_id"];
	        this.remove_bot_token = source["remove_bot_token"];
	        this.remove_app_token = source["remove_app_token"];
	        this.enabled = source["enabled"];
	        this.bot_token = source["bot_token"];
	        this.bot_token_ref = source["bot_token_ref"];
	        this.app_token = source["app_token"];
	        this.app_token_ref = source["app_token_ref"];
	        this.api_token = source["api_token"];
	        this.api_token_ref = source["api_token_ref"];
	        this.account = source["account"];
	        this.api_url = source["api_url"];
	        this.profile = source["profile"];
	        this.max_history = source["max_history"];
	        this.max_contacts = source["max_contacts"];
	        this.type = source["type"];
	        this.display_name = source["display_name"];
	        this.owner_user_id = source["owner_user_id"];
	        this.conversations = source["conversations"];
	        this.reply_chat_ids = source["reply_chat_ids"];
	    }
	}
	export class ChannelTemplateField {
	    key: string;
	    label: string;
	    type: string;
	    required: boolean;
	    placeholder?: string;
	    description?: string;
	    default_value?: any;
	
	    static createFrom(source: any = {}) {
	        return new ChannelTemplateField(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.label = source["label"];
	        this.type = source["type"];
	        this.required = source["required"];
	        this.placeholder = source["placeholder"];
	        this.description = source["description"];
	        this.default_value = source["default_value"];
	    }
	}
	export class ChannelTemplate {
	    type: string;
	    display_name: string;
	    description: string;
	    icon: string;
	    fields: ChannelTemplateField[];
	    doc_url: string;
	    supported: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ChannelTemplate(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.type = source["type"];
	        this.display_name = source["display_name"];
	        this.description = source["description"];
	        this.icon = source["icon"];
	        this.fields = this.convertValues(source["fields"], ChannelTemplateField);
	        this.doc_url = source["doc_url"];
	        this.supported = source["supported"];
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

export namespace commandbridge {
	
	export class CancelAck {
	    invocationId: string;
	    accepted: boolean;
	    reason?: string;
	
	    static createFrom(source: any = {}) {
	        return new CancelAck(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.invocationId = source["invocationId"];
	        this.accepted = source["accepted"];
	        this.reason = source["reason"];
	    }
	}
	export class Owner {
	    userId: string;
	    sessionId: string;
	    workspaceId: string;
	
	    static createFrom(source: any = {}) {
	        return new Owner(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.userId = source["userId"];
	        this.sessionId = source["sessionId"];
	        this.workspaceId = source["workspaceId"];
	    }
	}
	export class CancelRequest {
	    sessionId: string;
	    invocationId: string;
	    generation: number;
	    capabilityId: string;
	    owner: Owner;
	
	    static createFrom(source: any = {}) {
	        return new CancelRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.sessionId = source["sessionId"];
	        this.invocationId = source["invocationId"];
	        this.generation = source["generation"];
	        this.capabilityId = source["capabilityId"];
	        this.owner = this.convertValues(source["owner"], Owner);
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
	export class DialogProof {
	    dialogId: string;
	    kind: string;
	    scopeGeneration: number;
	    commandId: string;
	    triggerSpec: string;
	
	    static createFrom(source: any = {}) {
	        return new DialogProof(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.dialogId = source["dialogId"];
	        this.kind = source["kind"];
	        this.scopeGeneration = source["scopeGeneration"];
	        this.commandId = source["commandId"];
	        this.triggerSpec = source["triggerSpec"];
	    }
	}
	export class Invocation {
	    sessionId: string;
	    invocationId: string;
	    commandId: string;
	    generation: number;
	    capabilityId: string;
	    ownership: string;
	    source: string;
	    occurrenceId?: string;
	    sourceEventId?: string;
	    eventId?: string;
	    dialogProof?: DialogProof;
	
	    static createFrom(source: any = {}) {
	        return new Invocation(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.sessionId = source["sessionId"];
	        this.invocationId = source["invocationId"];
	        this.commandId = source["commandId"];
	        this.generation = source["generation"];
	        this.capabilityId = source["capabilityId"];
	        this.ownership = source["ownership"];
	        this.source = source["source"];
	        this.occurrenceId = source["occurrenceId"];
	        this.sourceEventId = source["sourceEventId"];
	        this.eventId = source["eventId"];
	        this.dialogProof = this.convertValues(source["dialogProof"], DialogProof);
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
	export class Input {
	    sessionId: string;
	    source: string;
	    key: string;
	    generation: number;
	    kind: number;
	    repeat?: boolean;
	    invocation: Invocation;
	    owner: Owner;
	
	    static createFrom(source: any = {}) {
	        return new Input(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.sessionId = source["sessionId"];
	        this.source = source["source"];
	        this.key = source["key"];
	        this.generation = source["generation"];
	        this.kind = source["kind"];
	        this.repeat = source["repeat"];
	        this.invocation = this.convertValues(source["invocation"], Invocation);
	        this.owner = this.convertValues(source["owner"], Owner);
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
	
	export class InvocationAck {
	    invocationId: string;
	    accepted: boolean;
	    reason?: string;
	
	    static createFrom(source: any = {}) {
	        return new InvocationAck(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.invocationId = source["invocationId"];
	        this.accepted = source["accepted"];
	        this.reason = source["reason"];
	    }
	}
	export class LifecycleEvent {
	    kind: number;
	    sessionId: string;
	    generation?: number;
	    input?: Input;
	
	    static createFrom(source: any = {}) {
	        return new LifecycleEvent(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.kind = source["kind"];
	        this.sessionId = source["sessionId"];
	        this.generation = source["generation"];
	        this.input = this.convertValues(source["input"], Input);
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
	
	export class Result {
	    sessionId: string;
	    invocationId: string;
	    commandId: string;
	    generation: number;
	    capabilityId: string;
	    ownership: string;
	    occurrenceId?: string;
	    sourceEventId?: string;
	    eventId?: string;
	    dialogProof?: DialogProof;
	    owner: Owner;
	    status: string;
	    payload?: number[];
	
	    static createFrom(source: any = {}) {
	        return new Result(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.sessionId = source["sessionId"];
	        this.invocationId = source["invocationId"];
	        this.commandId = source["commandId"];
	        this.generation = source["generation"];
	        this.capabilityId = source["capabilityId"];
	        this.ownership = source["ownership"];
	        this.occurrenceId = source["occurrenceId"];
	        this.sourceEventId = source["sourceEventId"];
	        this.eventId = source["eventId"];
	        this.dialogProof = this.convertValues(source["dialogProof"], DialogProof);
	        this.owner = this.convertValues(source["owner"], Owner);
	        this.status = source["status"];
	        this.payload = source["payload"];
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
	export class ResultAck {
	    invocationId: string;
	    accepted: boolean;
	    reason?: string;
	
	    static createFrom(source: any = {}) {
	        return new ResultAck(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.invocationId = source["invocationId"];
	        this.accepted = source["accepted"];
	        this.reason = source["reason"];
	    }
	}

}

export namespace commandui {
	
	export class ExternalUISurfaceContext {
	    surfaceType: string;
	    surfaceId: string;
	    title?: string;
	    mode?: string;
	    selection?: number[];
	    focus?: number[];
	    content?: number[];
	    metadata?: number[];
	    snapshotVersion: string;
	    // Go type: time
	    capturedAt?: any;
	    staleAfterMs?: number;
	
	    static createFrom(source: any = {}) {
	        return new ExternalUISurfaceContext(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.surfaceType = source["surfaceType"];
	        this.surfaceId = source["surfaceId"];
	        this.title = source["title"];
	        this.mode = source["mode"];
	        this.selection = source["selection"];
	        this.focus = source["focus"];
	        this.content = source["content"];
	        this.metadata = source["metadata"];
	        this.snapshotVersion = source["snapshotVersion"];
	        this.capturedAt = this.convertValues(source["capturedAt"], null);
	        this.staleAfterMs = source["staleAfterMs"];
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
	export class ExternalUIDestination {
	    workspaceId: string;
	    tabId?: string;
	    surface: ExternalUISurfaceContext;
	
	    static createFrom(source: any = {}) {
	        return new ExternalUIDestination(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.workspaceId = source["workspaceId"];
	        this.tabId = source["tabId"];
	        this.surface = this.convertValues(source["surface"], ExternalUISurfaceContext);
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
	export class ExternalUIConnectionStatus {
	    state: string;
	    connectionId?: string;
	    generation?: string;
	    owner: commandbridge.Owner;
	    target: ExternalUIDestination;
	    targetSnapshotId?: string;
	    contextVersion?: string;
	    // Go type: time
	    expiresAt?: any;
	
	    static createFrom(source: any = {}) {
	        return new ExternalUIConnectionStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.state = source["state"];
	        this.connectionId = source["connectionId"];
	        this.generation = source["generation"];
	        this.owner = this.convertValues(source["owner"], commandbridge.Owner);
	        this.target = this.convertValues(source["target"], ExternalUIDestination);
	        this.targetSnapshotId = source["targetSnapshotId"];
	        this.contextVersion = source["contextVersion"];
	        this.expiresAt = this.convertValues(source["expiresAt"], null);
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
	export class ExternalUIContextPublication {
	    owner: commandbridge.Owner;
	    connectionId: string;
	    generation: string;
	    expectedTargetSnapshotId: string;
	    expectedContextVersion: string;
	    target: ExternalUIDestination;
	
	    static createFrom(source: any = {}) {
	        return new ExternalUIContextPublication(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.owner = this.convertValues(source["owner"], commandbridge.Owner);
	        this.connectionId = source["connectionId"];
	        this.generation = source["generation"];
	        this.expectedTargetSnapshotId = source["expectedTargetSnapshotId"];
	        this.expectedContextVersion = source["expectedContextVersion"];
	        this.target = this.convertValues(source["target"], ExternalUIDestination);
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
	
	export class ExternalUIHandoff {
	    invocationId: string;
	    commandId: string;
	    arguments: number[];
	    receiptId: string;
	    targetSnapshotId: string;
	    contextVersion: string;
	    target: ExternalUIDestination;
	
	    static createFrom(source: any = {}) {
	        return new ExternalUIHandoff(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.invocationId = source["invocationId"];
	        this.commandId = source["commandId"];
	        this.arguments = source["arguments"];
	        this.receiptId = source["receiptId"];
	        this.targetSnapshotId = source["targetSnapshotId"];
	        this.contextVersion = source["contextVersion"];
	        this.target = this.convertValues(source["target"], ExternalUIDestination);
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
	export class ExternalUIInvitation {
	    invitation: string;
	    // Go type: time
	    expiresAt: any;
	
	    static createFrom(source: any = {}) {
	        return new ExternalUIInvitation(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.invitation = source["invitation"];
	        this.expiresAt = this.convertValues(source["expiresAt"], null);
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
	export class ExternalUILease {
	    owner: commandbridge.Owner;
	    connectionId: string;
	    generation: string;
	
	    static createFrom(source: any = {}) {
	        return new ExternalUILease(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.owner = this.convertValues(source["owner"], commandbridge.Owner);
	        this.connectionId = source["connectionId"];
	        this.generation = source["generation"];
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
	
	export class Handoff {
	    ticket: string;
	    invocationId: string;
	    commandId: string;
	    handoffId: string;
	
	    static createFrom(source: any = {}) {
	        return new Handoff(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ticket = source["ticket"];
	        this.invocationId = source["invocationId"];
	        this.commandId = source["commandId"];
	        this.handoffId = source["handoffId"];
	    }
	}
	export class Reservation {
	    ticket: string;
	    invocationId: string;
	    commandId: string;
	
	    static createFrom(source: any = {}) {
	        return new Reservation(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ticket = source["ticket"];
	        this.invocationId = source["invocationId"];
	        this.commandId = source["commandId"];
	    }
	}

}

export namespace config {
	
	export class MaintenanceSettings {
	    job_retention_hours: number;
	    runs_per_job_keep: number;
	    chat_tool_calls_retention_days: number;
	    vacuum_min_free_bytes: number;
	    command_invocation_retention_days: number;
	    command_invocations_per_user_keep: number;
	    command_invocations_system_keep: number;
	    command_activation_terminal_retention_days: number;
	    command_activation_terminal_keep_per_user: number;
	    command_job_activation_lease_seconds: number;
	
	    static createFrom(source: any = {}) {
	        return new MaintenanceSettings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.job_retention_hours = source["job_retention_hours"];
	        this.runs_per_job_keep = source["runs_per_job_keep"];
	        this.chat_tool_calls_retention_days = source["chat_tool_calls_retention_days"];
	        this.vacuum_min_free_bytes = source["vacuum_min_free_bytes"];
	        this.command_invocation_retention_days = source["command_invocation_retention_days"];
	        this.command_invocations_per_user_keep = source["command_invocations_per_user_keep"];
	        this.command_invocations_system_keep = source["command_invocations_system_keep"];
	        this.command_activation_terminal_retention_days = source["command_activation_terminal_retention_days"];
	        this.command_activation_terminal_keep_per_user = source["command_activation_terminal_keep_per_user"];
	        this.command_job_activation_lease_seconds = source["command_job_activation_lease_seconds"];
	    }
	}

}

export namespace contacts {
	
	export class AuthorizedContact {
	    id: string;
	    display_name: string;
	    username?: string;
	    authorized_at: string;
	
	    static createFrom(source: any = {}) {
	        return new AuthorizedContact(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.display_name = source["display_name"];
	        this.username = source["username"];
	        this.authorized_at = source["authorized_at"];
	    }
	}

}

export namespace contextprovider {
	
	export class ProviderMetadata {
	    name: string;
	    display_name: string;
	    description: string;
	    default_enabled: boolean;
	    default_budget: number;
	    supports_settings: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ProviderMetadata(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.display_name = source["display_name"];
	        this.description = source["description"];
	        this.default_enabled = source["default_enabled"];
	        this.default_budget = source["default_budget"];
	        this.supports_settings = source["supports_settings"];
	    }
	}

}

export namespace controllers {
	
	export class ChannelInfo {
	    name: string;
	    connected: boolean;
	    contacts: contacts.AuthorizedContact[];
	    maxContacts: number;
	
	    static createFrom(source: any = {}) {
	        return new ChannelInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.connected = source["connected"];
	        this.contacts = this.convertValues(source["contacts"], contacts.AuthorizedContact);
	        this.maxContacts = source["maxContacts"];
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
	export class PermissionDiagnostic {
	    code: string;
	    domain: string;
	    profile: string;
	
	    static createFrom(source: any = {}) {
	        return new PermissionDiagnostic(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.code = source["code"];
	        this.domain = source["domain"];
	        this.profile = source["profile"];
	    }
	}
	export class PermissionView {
	    id: string;
	    domain: string;
	    scope: string;
	    scopeKey: string;
	    effect: string;
	    origin: string;
	    resource: string;
	    operation: string;
	    resourceKind: string;
	    createdAt: string;
	    revokedAt: string;
	    expiresAt: string;
	
	    static createFrom(source: any = {}) {
	        return new PermissionView(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.domain = source["domain"];
	        this.scope = source["scope"];
	        this.scopeKey = source["scopeKey"];
	        this.effect = source["effect"];
	        this.origin = source["origin"];
	        this.resource = source["resource"];
	        this.operation = source["operation"];
	        this.resourceKind = source["resourceKind"];
	        this.createdAt = source["createdAt"];
	        this.revokedAt = source["revokedAt"];
	        this.expiresAt = source["expiresAt"];
	    }
	}
	export class PermissionSnapshot {
	    rules: PermissionView[];
	    migrationErrors: PermissionDiagnostic[];
	
	    static createFrom(source: any = {}) {
	        return new PermissionSnapshot(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.rules = this.convertValues(source["rules"], PermissionView);
	        this.migrationErrors = this.convertValues(source["migrationErrors"], PermissionDiagnostic);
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

export namespace credentials {
	
	export class ManagedCredentialSummary {
	    id: string;
	    pattern: string;
	    source: string;
	    integration: string;
	    consumerId: string;
	    state: string;
	    unreadable: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ManagedCredentialSummary(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.pattern = source["pattern"];
	        this.source = source["source"];
	        this.integration = source["integration"];
	        this.consumerId = source["consumerId"];
	        this.state = source["state"];
	        this.unreadable = source["unreadable"];
	    }
	}
	export class OAuthSnapshotInfo {
	    id: string;
	    consumerId: string;
	    name: string;
	    // Go type: time
	    createdAt: any;
	    // Go type: time
	    retainUntil: any;
	    location: string;
	    expired: boolean;
	
	    static createFrom(source: any = {}) {
	        return new OAuthSnapshotInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.consumerId = source["consumerId"];
	        this.name = source["name"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	        this.retainUntil = this.convertValues(source["retainUntil"], null);
	        this.location = source["location"];
	        this.expired = source["expired"];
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
	export class OAuthSourceConfig {
	    issuer: string;
	    clientId: string;
	    scopes?: string[];
	
	    static createFrom(source: any = {}) {
	        return new OAuthSourceConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.issuer = source["issuer"];
	        this.clientId = source["clientId"];
	        this.scopes = source["scopes"];
	    }
	}
	export class SourceConfig {
	    env?: string;
	    keyringTarget?: string;
	    keyringService?: string;
	    keyringUser?: string;
	    command?: string;
	    args?: string[];
	    timeoutSeconds?: number;
	    oauth?: OAuthSourceConfig;
	
	    static createFrom(source: any = {}) {
	        return new SourceConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.env = source["env"];
	        this.keyringTarget = source["keyringTarget"];
	        this.keyringService = source["keyringService"];
	        this.keyringUser = source["keyringUser"];
	        this.command = source["command"];
	        this.args = source["args"];
	        this.timeoutSeconds = source["timeoutSeconds"];
	        this.oauth = this.convertValues(source["oauth"], OAuthSourceConfig);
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
	export class VaultIntegrityStatus {
	    hasKeyringDEK: boolean;
	    hasMasterWrap: boolean;
	    keychainDekId: string;
	    wrapsDekId: string;
	    ok: boolean;
	    reason?: string;
	    unreadableCredentialIds?: string[];
	
	    static createFrom(source: any = {}) {
	        return new VaultIntegrityStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.hasKeyringDEK = source["hasKeyringDEK"];
	        this.hasMasterWrap = source["hasMasterWrap"];
	        this.keychainDekId = source["keychainDekId"];
	        this.wrapsDekId = source["wrapsDekId"];
	        this.ok = source["ok"];
	        this.reason = source["reason"];
	        this.unreadableCredentialIds = source["unreadableCredentialIds"];
	    }
	}

}

export namespace database {
	
	export class ChatMessage {
	    id: string;
	    // Go type: time
	    createdAt: any;
	    // Go type: time
	    updatedAt: any;
	    conversationId: string;
	    parentId?: string;
	    turnId?: string;
	    role: string;
	    content: string;
	    reasoning?: string;
	    media?: string;
	    audio?: string;
	    audioMimeType?: string;
	    promptTokens?: number;
	    completionTokens?: number;
	    totalTokens?: number;
	    cacheReadTokens?: number;
	    cacheWriteTokens?: number;
	    cacheMissTokens?: number;
	    model?: string;
	    source?: string;
	    pinned: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ChatMessage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	        this.updatedAt = this.convertValues(source["updatedAt"], null);
	        this.conversationId = source["conversationId"];
	        this.parentId = source["parentId"];
	        this.turnId = source["turnId"];
	        this.role = source["role"];
	        this.content = source["content"];
	        this.reasoning = source["reasoning"];
	        this.media = source["media"];
	        this.audio = source["audio"];
	        this.audioMimeType = source["audioMimeType"];
	        this.promptTokens = source["promptTokens"];
	        this.completionTokens = source["completionTokens"];
	        this.totalTokens = source["totalTokens"];
	        this.cacheReadTokens = source["cacheReadTokens"];
	        this.cacheWriteTokens = source["cacheWriteTokens"];
	        this.cacheMissTokens = source["cacheMissTokens"];
	        this.model = source["model"];
	        this.source = source["source"];
	        this.pinned = source["pinned"];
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
	export class CompactionResult {
	    mode: string;
	    walCheckpointed: boolean;
	    freeBytesBefore: number;
	    totalSizeBefore: number;
	    totalSizeAfter: number;
	    reclaimedBytes: number;
	
	    static createFrom(source: any = {}) {
	        return new CompactionResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.walCheckpointed = source["walCheckpointed"];
	        this.freeBytesBefore = source["freeBytesBefore"];
	        this.totalSizeBefore = source["totalSizeBefore"];
	        this.totalSizeAfter = source["totalSizeAfter"];
	        this.reclaimedBytes = source["reclaimedBytes"];
	    }
	}
	export class ContextRule {
	    id: string;
	    // Go type: time
	    createdAt: any;
	    // Go type: time
	    updatedAt: any;
	    displayName?: string;
	    sourceLabel?: string;
	    origin: string;
	    source: string;
	    name: string;
	    patterns: string[];
	    instructions: string;
	    disabled: boolean;
	    digest?: string;
	
	    static createFrom(source: any = {}) {
	        return new ContextRule(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	        this.updatedAt = this.convertValues(source["updatedAt"], null);
	        this.displayName = source["displayName"];
	        this.sourceLabel = source["sourceLabel"];
	        this.origin = source["origin"];
	        this.source = source["source"];
	        this.name = source["name"];
	        this.patterns = source["patterns"];
	        this.instructions = source["instructions"];
	        this.disabled = source["disabled"];
	        this.digest = source["digest"];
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
	export class Conversation {
	    id: string;
	    // Go type: time
	    createdAt: any;
	    // Go type: time
	    updatedAt: any;
	    profileSlug?: string;
	    userId?: string;
	    title: string;
	    channel?: string;
	    contact_id?: string;
	    messages?: ChatMessage[];
	    message_count: number;
	    kind?: string;
	    parentConversationId?: string;
	    latestStatus?: string;
	    agentWorkDir?: string;
	    summary?: string;
	    summary_up_to_message_id?: string;
	    summarizing_in_progress?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Conversation(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	        this.updatedAt = this.convertValues(source["updatedAt"], null);
	        this.profileSlug = source["profileSlug"];
	        this.userId = source["userId"];
	        this.title = source["title"];
	        this.channel = source["channel"];
	        this.contact_id = source["contact_id"];
	        this.messages = this.convertValues(source["messages"], ChatMessage);
	        this.message_count = source["message_count"];
	        this.kind = source["kind"];
	        this.parentConversationId = source["parentConversationId"];
	        this.latestStatus = source["latestStatus"];
	        this.agentWorkDir = source["agentWorkDir"];
	        this.summary = source["summary"];
	        this.summary_up_to_message_id = source["summary_up_to_message_id"];
	        this.summarizing_in_progress = source["summarizing_in_progress"];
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
	export class ConversationListResult {
	    conversations: Conversation[];
	    total: number;
	
	    static createFrom(source: any = {}) {
	        return new ConversationListResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.conversations = this.convertValues(source["conversations"], Conversation);
	        this.total = source["total"];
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
	export class CustomAction {
	    id: string;
	    label: string;
	    icon?: string;
	    surfaces?: string[];
	    event?: string;
	    payload_template?: string;
	    link?: string;
	    when?: string;
	    danger?: boolean;
	    confirm?: string;
	
	    static createFrom(source: any = {}) {
	        return new CustomAction(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.label = source["label"];
	        this.icon = source["icon"];
	        this.surfaces = source["surfaces"];
	        this.event = source["event"];
	        this.payload_template = source["payload_template"];
	        this.link = source["link"];
	        this.when = source["when"];
	        this.danger = source["danger"];
	        this.confirm = source["confirm"];
	    }
	}
	export class DatabaseStats {
	    path: string;
	    fileSizeBytes: number;
	    walSizeBytes: number;
	    totalSizeBytes: number;
	    pageSize: number;
	    pageCount: number;
	    freelistCount: number;
	    freeBytes: number;
	    autoVacuumMode: string;
	
	    static createFrom(source: any = {}) {
	        return new DatabaseStats(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	        this.fileSizeBytes = source["fileSizeBytes"];
	        this.walSizeBytes = source["walSizeBytes"];
	        this.totalSizeBytes = source["totalSizeBytes"];
	        this.pageSize = source["pageSize"];
	        this.pageCount = source["pageCount"];
	        this.freelistCount = source["freelistCount"];
	        this.freeBytes = source["freeBytes"];
	        this.autoVacuumMode = source["autoVacuumMode"];
	    }
	}
	export class MemoryRecord {
	    id: string;
	    // Go type: time
	    createdAt: any;
	    // Go type: time
	    updatedAt: any;
	    userId?: string;
	    content: string;
	    summary?: string;
	    loadPolicy: string;
	    archivedFromPolicy?: string;
	    kind: string;
	    scope: string;
	    scopeRef?: string;
	    tags?: string;
	    importance: number;
	    confidence: number;
	    sourceType?: string;
	    sourceId?: string;
	    // Go type: time
	    lastUsedAt?: any;
	    // Go type: time
	    expiresAt?: any;
	
	    static createFrom(source: any = {}) {
	        return new MemoryRecord(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	        this.updatedAt = this.convertValues(source["updatedAt"], null);
	        this.userId = source["userId"];
	        this.content = source["content"];
	        this.summary = source["summary"];
	        this.loadPolicy = source["loadPolicy"];
	        this.archivedFromPolicy = source["archivedFromPolicy"];
	        this.kind = source["kind"];
	        this.scope = source["scope"];
	        this.scopeRef = source["scopeRef"];
	        this.tags = source["tags"];
	        this.importance = source["importance"];
	        this.confidence = source["confidence"];
	        this.sourceType = source["sourceType"];
	        this.sourceId = source["sourceId"];
	        this.lastUsedAt = this.convertValues(source["lastUsedAt"], null);
	        this.expiresAt = this.convertValues(source["expiresAt"], null);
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
	export class MessagePresentation {
	    ChildCount: number;
	
	    static createFrom(source: any = {}) {
	        return new MessagePresentation(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ChildCount = source["ChildCount"];
	    }
	}
	export class MessageSearchResult {
	    conversation_id: string;
	    conversation_title: string;
	    message_id: string;
	    role: string;
	    snippet: string;
	    rank: number;
	    // Go type: time
	    created_at: any;
	
	    static createFrom(source: any = {}) {
	        return new MessageSearchResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.conversation_id = source["conversation_id"];
	        this.conversation_title = source["conversation_title"];
	        this.message_id = source["message_id"];
	        this.role = source["role"];
	        this.snippet = source["snippet"];
	        this.rank = source["rank"];
	        this.created_at = this.convertValues(source["created_at"], null);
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
	export class PluginInstallation {
	    discoveryRepositoryId?: string;
	    id: string;
	    // Go type: time
	    createdAt: any;
	    // Go type: time
	    updatedAt: any;
	    disabled: boolean;
	    origin: string;
	    name: string;
	    digest: string;
	    version: string;
	    description?: string;
	
	    static createFrom(source: any = {}) {
	        return new PluginInstallation(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.discoveryRepositoryId = source["discoveryRepositoryId"];
	        this.id = source["id"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	        this.updatedAt = this.convertValues(source["updatedAt"], null);
	        this.disabled = source["disabled"];
	        this.origin = source["origin"];
	        this.name = source["name"];
	        this.digest = source["digest"];
	        this.version = source["version"];
	        this.description = source["description"];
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
	export class Session {
	    id: string;
	    // Go type: time
	    createdAt: any;
	    // Go type: time
	    updatedAt: any;
	    userId: string;
	    // Go type: time
	    expiresAt: any;
	    // Go type: time
	    lastUsedAt?: any;
	    // Go type: time
	    revokedAt?: any;
	    clientLabel?: string;
	
	    static createFrom(source: any = {}) {
	        return new Session(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	        this.updatedAt = this.convertValues(source["updatedAt"], null);
	        this.userId = source["userId"];
	        this.expiresAt = this.convertValues(source["expiresAt"], null);
	        this.lastUsedAt = this.convertValues(source["lastUsedAt"], null);
	        this.revokedAt = this.convertValues(source["revokedAt"], null);
	        this.clientLabel = source["clientLabel"];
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
	export class TaskNote {
	    id: string;
	    // Go type: time
	    createdAt: any;
	    // Go type: time
	    updatedAt: any;
	    userId?: string;
	    task_id: string;
	    type: number;
	    content: string;
	    author_name?: string;
	    author_id?: string;
	    source?: string;
	    external_id?: string;
	    external_parent_id?: string;
	    // Go type: time
	    external_updated_at?: any;
	
	    static createFrom(source: any = {}) {
	        return new TaskNote(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	        this.updatedAt = this.convertValues(source["updatedAt"], null);
	        this.userId = source["userId"];
	        this.task_id = source["task_id"];
	        this.type = source["type"];
	        this.content = source["content"];
	        this.author_name = source["author_name"];
	        this.author_id = source["author_id"];
	        this.source = source["source"];
	        this.external_id = source["external_id"];
	        this.external_parent_id = source["external_parent_id"];
	        this.external_updated_at = this.convertValues(source["external_updated_at"], null);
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
	export class TaskListWorkflow {
	    id: string;
	    // Go type: time
	    createdAt: any;
	    // Go type: time
	    updatedAt: any;
	    task_list_id: string;
	    statuses: string;
	    allowed_transitions: string;
	    initial_status_id: number;
	    task_list?: TaskList;
	
	    static createFrom(source: any = {}) {
	        return new TaskListWorkflow(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	        this.updatedAt = this.convertValues(source["updatedAt"], null);
	        this.task_list_id = source["task_list_id"];
	        this.statuses = source["statuses"];
	        this.allowed_transitions = source["allowed_transitions"];
	        this.initial_status_id = source["initial_status_id"];
	        this.task_list = this.convertValues(source["task_list"], TaskList);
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
	export class TaskList {
	    id: string;
	    // Go type: time
	    createdAt: any;
	    // Go type: time
	    updatedAt: any;
	    userId?: string;
	    title: string;
	    slug?: string;
	    description: string;
	    preferred_view_mode: string;
	    validation_policy?: string;
	    custom_actions?: string;
	    conversation_id?: string;
	    workflow?: TaskListWorkflow;
	    tasks?: Task[];
	    task_count: number;
	
	    static createFrom(source: any = {}) {
	        return new TaskList(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	        this.updatedAt = this.convertValues(source["updatedAt"], null);
	        this.userId = source["userId"];
	        this.title = source["title"];
	        this.slug = source["slug"];
	        this.description = source["description"];
	        this.preferred_view_mode = source["preferred_view_mode"];
	        this.validation_policy = source["validation_policy"];
	        this.custom_actions = source["custom_actions"];
	        this.conversation_id = source["conversation_id"];
	        this.workflow = this.convertValues(source["workflow"], TaskListWorkflow);
	        this.tasks = this.convertValues(source["tasks"], Task);
	        this.task_count = source["task_count"];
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
	export class Task {
	    id: string;
	    // Go type: time
	    createdAt: any;
	    // Go type: time
	    updatedAt: any;
	    task_list_id: string;
	    title: string;
	    description: string;
	    code?: string;
	    link?: string;
	    status_id: number;
	    parent_id?: string;
	    order: number;
	    assignee_name?: string;
	    assignee_id?: string;
	    creator_name?: string;
	    creator_id?: string;
	    // Go type: time
	    due_date?: any;
	    // Go type: time
	    completed_at?: any;
	    conversation_id?: string;
	    task_list?: TaskList;
	    parent?: Task;
	    subtasks?: Task[];
	    notes?: TaskNote[];
	
	    static createFrom(source: any = {}) {
	        return new Task(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	        this.updatedAt = this.convertValues(source["updatedAt"], null);
	        this.task_list_id = source["task_list_id"];
	        this.title = source["title"];
	        this.description = source["description"];
	        this.code = source["code"];
	        this.link = source["link"];
	        this.status_id = source["status_id"];
	        this.parent_id = source["parent_id"];
	        this.order = source["order"];
	        this.assignee_name = source["assignee_name"];
	        this.assignee_id = source["assignee_id"];
	        this.creator_name = source["creator_name"];
	        this.creator_id = source["creator_id"];
	        this.due_date = this.convertValues(source["due_date"], null);
	        this.completed_at = this.convertValues(source["completed_at"], null);
	        this.conversation_id = source["conversation_id"];
	        this.task_list = this.convertValues(source["task_list"], TaskList);
	        this.parent = this.convertValues(source["parent"], Task);
	        this.subtasks = this.convertValues(source["subtasks"], Task);
	        this.notes = this.convertValues(source["notes"], TaskNote);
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
	
	export class TaskListCustomActions {
	    actions?: CustomAction[];
	
	    static createFrom(source: any = {}) {
	        return new TaskListCustomActions(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.actions = this.convertValues(source["actions"], CustomAction);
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
	
	export class TaskListWorkflowStatus {
	    id: number;
	    order: number;
	    label: string;
	    color: string;
	    icon: string;
	
	    static createFrom(source: any = {}) {
	        return new TaskListWorkflowStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.order = source["order"];
	        this.label = source["label"];
	        this.color = source["color"];
	        this.icon = source["icon"];
	    }
	}
	export class TaskListWorkflowSnapshot {
	    statuses: TaskListWorkflowStatus[];
	    transitions: Record<number, Array<number>>;
	    initialStatusId: number;
	
	    static createFrom(source: any = {}) {
	        return new TaskListWorkflowSnapshot(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.statuses = this.convertValues(source["statuses"], TaskListWorkflowStatus);
	        this.transitions = source["transitions"];
	        this.initialStatusId = source["initialStatusId"];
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
	
	
	export class TaskPage {
	    task_list: TaskList;
	    tasks: Task[];
	    next_cursor?: string;
	    has_more: boolean;
	    total_count: number;
	
	    static createFrom(source: any = {}) {
	        return new TaskPage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.task_list = this.convertValues(source["task_list"], TaskList);
	        this.tasks = this.convertValues(source["tasks"], Task);
	        this.next_cursor = source["next_cursor"];
	        this.has_more = source["has_more"];
	        this.total_count = source["total_count"];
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
	export class User {
	    id: string;
	    // Go type: time
	    createdAt: any;
	    // Go type: time
	    updatedAt: any;
	    username: string;
	    displayName: string;
	    role: string;
	    isActive: boolean;
	    // Go type: time
	    lastLoginAt?: any;
	
	    static createFrom(source: any = {}) {
	        return new User(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	        this.updatedAt = this.convertValues(source["updatedAt"], null);
	        this.username = source["username"];
	        this.displayName = source["displayName"];
	        this.role = source["role"];
	        this.isActive = source["isActive"];
	        this.lastLoginAt = this.convertValues(source["lastLoginAt"], null);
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

export namespace hotkey {
	
	export class OwnershipCombination {
	    key: number;
	    modifiers: number;
	
	    static createFrom(source: any = {}) {
	        return new OwnershipCombination(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.key = source["key"];
	        this.modifiers = source["modifiers"];
	    }
	}
	export class OwnershipFrame {
	    version: number;
	    instanceId: string;
	    revision: number;
	    platform: string;
	    combinations: OwnershipCombination[];
	
	    static createFrom(source: any = {}) {
	        return new OwnershipFrame(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.instanceId = source["instanceId"];
	        this.revision = source["revision"];
	        this.platform = source["platform"];
	        this.combinations = this.convertValues(source["combinations"], OwnershipCombination);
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

export namespace jobprofilegrant {
	
	export class Grant {
	    jobId: string;
	    targetProfileSlug: string;
	    delegationFingerprint: string;
	    // Go type: time
	    grantedAt: any;
	
	    static createFrom(source: any = {}) {
	        return new Grant(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.jobId = source["jobId"];
	        this.targetProfileSlug = source["targetProfileSlug"];
	        this.delegationFingerprint = source["delegationFingerprint"];
	        this.grantedAt = this.convertValues(source["grantedAt"], null);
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

export namespace jobs {
	
	export class CatalogEntry {
	    id?: string;
	    mcp_server_id?: string;
	    name: string;
	    description: string;
	    schema: number[];
	    source: string;
	    origin?: string;
	    risk?: string;
	    availability_status?: string;
	    availability_reason?: string;
	
	    static createFrom(source: any = {}) {
	        return new CatalogEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.mcp_server_id = source["mcp_server_id"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.schema = source["schema"];
	        this.source = source["source"];
	        this.origin = source["origin"];
	        this.risk = source["risk"];
	        this.availability_status = source["availability_status"];
	        this.availability_reason = source["availability_reason"];
	    }
	}
	export class DryRunConfig {
	    enabled?: boolean;
	    mock_output?: Record<string, any>;
	
	    static createFrom(source: any = {}) {
	        return new DryRunConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.mock_output = source["mock_output"];
	    }
	}
	export class TriggerInfo {
	    type: string;
	    // Go type: time
	    at: any;
	    event?: string;
	    expression?: string;
	    every?: string;
	    keys?: string;
	    when?: string;
	    data?: Record<string, any>;
	
	    static createFrom(source: any = {}) {
	        return new TriggerInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.type = source["type"];
	        this.at = this.convertValues(source["at"], null);
	        this.event = source["event"];
	        this.expression = source["expression"];
	        this.every = source["every"];
	        this.keys = source["keys"];
	        this.when = source["when"];
	        this.data = source["data"];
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
	export class RunLog {
	    run_id: string;
	    job_id: string;
	    tool_name?: string;
	    trigger: TriggerInfo;
	    status: string;
	    // Go type: time
	    queued_at: any;
	    // Go type: time
	    started_at: any;
	    // Go type: time
	    completed_at?: any;
	    duration?: string;
	    resolved_inputs?: Record<string, any>;
	    output?: Record<string, any>;
	    output_size?: number;
	    error?: string;
	    retry_count?: number;
	    events_emitted?: string[];
	    is_dry_run?: boolean;
	    replayable: boolean;
	
	    static createFrom(source: any = {}) {
	        return new RunLog(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.run_id = source["run_id"];
	        this.job_id = source["job_id"];
	        this.tool_name = source["tool_name"];
	        this.trigger = this.convertValues(source["trigger"], TriggerInfo);
	        this.status = source["status"];
	        this.queued_at = this.convertValues(source["queued_at"], null);
	        this.started_at = this.convertValues(source["started_at"], null);
	        this.completed_at = this.convertValues(source["completed_at"], null);
	        this.duration = source["duration"];
	        this.resolved_inputs = source["resolved_inputs"];
	        this.output = source["output"];
	        this.output_size = source["output_size"];
	        this.error = source["error"];
	        this.retry_count = source["retry_count"];
	        this.events_emitted = source["events_emitted"];
	        this.is_dry_run = source["is_dry_run"];
	        this.replayable = source["replayable"];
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
	export class DryRunResult {
	    success: boolean;
	    output?: Record<string, any>;
	    error?: string;
	    run_log?: RunLog;
	
	    static createFrom(source: any = {}) {
	        return new DryRunResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.success = source["success"];
	        this.output = source["output"];
	        this.error = source["error"];
	        this.run_log = this.convertValues(source["run_log"], RunLog);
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
	export class ErrorPolicy {
	    strategy?: string;
	    max_retries?: number;
	    retry_delay?: string;
	    backoff?: string;
	    on_exhausted?: string;
	    notify_channels?: string[];
	
	    static createFrom(source: any = {}) {
	        return new ErrorPolicy(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.strategy = source["strategy"];
	        this.max_retries = source["max_retries"];
	        this.retry_delay = source["retry_delay"];
	        this.backoff = source["backoff"];
	        this.on_exhausted = source["on_exhausted"];
	        this.notify_channels = source["notify_channels"];
	    }
	}
	export class EventEntry {
	    id?: string;
	    // Go type: time
	    timestamp: any;
	    type: string;
	    job_id: string;
	    run_id?: string;
	    event?: string;
	    message?: string;
	    data?: Record<string, any>;
	
	    static createFrom(source: any = {}) {
	        return new EventEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.timestamp = this.convertValues(source["timestamp"], null);
	        this.type = source["type"];
	        this.job_id = source["job_id"];
	        this.run_id = source["run_id"];
	        this.event = source["event"];
	        this.message = source["message"];
	        this.data = source["data"];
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
	export class PayloadFilter {
	    include?: string[];
	    exclude?: string[];
	
	    static createFrom(source: any = {}) {
	        return new PayloadFilter(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.include = source["include"];
	        this.exclude = source["exclude"];
	    }
	}
	export class EventsConfig {
	    on_success?: string;
	    on_failure?: string;
	    emit_when?: string;
	    for_each?: string;
	    payload_template?: string;
	    payload_filter?: PayloadFilter;
	
	    static createFrom(source: any = {}) {
	        return new EventsConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.on_success = source["on_success"];
	        this.on_failure = source["on_failure"];
	        this.emit_when = source["emit_when"];
	        this.for_each = source["for_each"];
	        this.payload_template = source["payload_template"];
	        this.payload_filter = this.convertValues(source["payload_filter"], PayloadFilter);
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
	export class Metadata {
	    created_at?: string;
	    created_by?: string;
	    updated_at?: string;
	
	    static createFrom(source: any = {}) {
	        return new Metadata(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.created_at = source["created_at"];
	        this.created_by = source["created_by"];
	        this.updated_at = source["updated_at"];
	    }
	}
	export class OutputConfig {
	    schema?: number[];
	    map?: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new OutputConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.schema = source["schema"];
	        this.map = source["map"];
	    }
	}
	export class Trigger {
	    type: string;
	    expression?: string;
	    every?: string;
	    listen?: string;
	    keys?: string;
	    path?: string;
	    when?: string;
	
	    static createFrom(source: any = {}) {
	        return new Trigger(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.type = source["type"];
	        this.expression = source["expression"];
	        this.every = source["every"];
	        this.listen = source["listen"];
	        this.keys = source["keys"];
	        this.path = source["path"];
	        this.when = source["when"];
	    }
	}
	export class Job {
	    plugin_installation_id?: string;
	    id: string;
	    name: string;
	    description: string;
	    enabled: boolean;
	    pipeline?: string;
	    tags?: string[];
	    triggers: Trigger[];
	    tool: string;
	    inputs?: Record<string, any>;
	    output?: OutputConfig;
	    events?: EventsConfig;
	    error_policy?: ErrorPolicy;
	    max_runs_per_hour?: number;
	    dry_run?: DryRunConfig;
	    metadata?: Metadata;
	    last_run?: RunLog;
	    status: string;
	    pipeline_enabled: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Job(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.plugin_installation_id = source["plugin_installation_id"];
	        this.id = source["id"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.enabled = source["enabled"];
	        this.pipeline = source["pipeline"];
	        this.tags = source["tags"];
	        this.triggers = this.convertValues(source["triggers"], Trigger);
	        this.tool = source["tool"];
	        this.inputs = source["inputs"];
	        this.output = this.convertValues(source["output"], OutputConfig);
	        this.events = this.convertValues(source["events"], EventsConfig);
	        this.error_policy = this.convertValues(source["error_policy"], ErrorPolicy);
	        this.max_runs_per_hour = source["max_runs_per_hour"];
	        this.dry_run = this.convertValues(source["dry_run"], DryRunConfig);
	        this.metadata = this.convertValues(source["metadata"], Metadata);
	        this.last_run = this.convertValues(source["last_run"], RunLog);
	        this.status = source["status"];
	        this.pipeline_enabled = source["pipeline_enabled"];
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
	export class JobInfo {
	    id: string;
	    name: string;
	    description: string;
	    enabled: boolean;
	    effective_enabled: boolean;
	    pipeline_enabled: boolean;
	    pipeline?: string;
	    tags?: string[];
	    tool: string;
	    status: string;
	    triggers: Trigger[];
	    last_run?: RunLog;
	
	    static createFrom(source: any = {}) {
	        return new JobInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.enabled = source["enabled"];
	        this.effective_enabled = source["effective_enabled"];
	        this.pipeline_enabled = source["pipeline_enabled"];
	        this.pipeline = source["pipeline"];
	        this.tags = source["tags"];
	        this.tool = source["tool"];
	        this.status = source["status"];
	        this.triggers = this.convertValues(source["triggers"], Trigger);
	        this.last_run = this.convertValues(source["last_run"], RunLog);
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
	
	
	
	export class PipelineInfo {
	    name: string;
	    jobs: JobInfo[];
	
	    static createFrom(source: any = {}) {
	        return new PipelineInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.jobs = this.convertValues(source["jobs"], JobInfo);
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
	export class RunEvent {
	    id?: string;
	    run_id: string;
	    sequence: number;
	    // Go type: time
	    timestamp: any;
	    type: string;
	    message?: string;
	    data?: Record<string, any>;
	
	    static createFrom(source: any = {}) {
	        return new RunEvent(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.run_id = source["run_id"];
	        this.sequence = source["sequence"];
	        this.timestamp = this.convertValues(source["timestamp"], null);
	        this.type = source["type"];
	        this.message = source["message"];
	        this.data = source["data"];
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
	export class RunDetail {
	    run_id: string;
	    job_id: string;
	    tool_name?: string;
	    trigger: TriggerInfo;
	    status: string;
	    // Go type: time
	    queued_at: any;
	    // Go type: time
	    started_at: any;
	    // Go type: time
	    completed_at?: any;
	    duration?: string;
	    resolved_inputs?: Record<string, any>;
	    output?: Record<string, any>;
	    output_size?: number;
	    error?: string;
	    retry_count?: number;
	    events_emitted?: string[];
	    is_dry_run?: boolean;
	    replayable: boolean;
	    run_events: RunEvent[];
	    domain_events: EventEntry[];
	
	    static createFrom(source: any = {}) {
	        return new RunDetail(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.run_id = source["run_id"];
	        this.job_id = source["job_id"];
	        this.tool_name = source["tool_name"];
	        this.trigger = this.convertValues(source["trigger"], TriggerInfo);
	        this.status = source["status"];
	        this.queued_at = this.convertValues(source["queued_at"], null);
	        this.started_at = this.convertValues(source["started_at"], null);
	        this.completed_at = this.convertValues(source["completed_at"], null);
	        this.duration = source["duration"];
	        this.resolved_inputs = source["resolved_inputs"];
	        this.output = source["output"];
	        this.output_size = source["output_size"];
	        this.error = source["error"];
	        this.retry_count = source["retry_count"];
	        this.events_emitted = source["events_emitted"];
	        this.is_dry_run = source["is_dry_run"];
	        this.replayable = source["replayable"];
	        this.run_events = this.convertValues(source["run_events"], RunEvent);
	        this.domain_events = this.convertValues(source["domain_events"], EventEntry);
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
	
	
	export class TestToolResult {
	    success: boolean;
	    output?: Record<string, any>;
	    error?: string;
	    duration?: string;
	    blocked?: boolean;
	    origin?: string;
	    mcp_server_id?: string;
	    tool_name?: string;
	    tool_catalog_id?: string;
	
	    static createFrom(source: any = {}) {
	        return new TestToolResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.success = source["success"];
	        this.output = source["output"];
	        this.error = source["error"];
	        this.duration = source["duration"];
	        this.blocked = source["blocked"];
	        this.origin = source["origin"];
	        this.mcp_server_id = source["mcp_server_id"];
	        this.tool_name = source["tool_name"];
	        this.tool_catalog_id = source["tool_catalog_id"];
	    }
	}
	

}

export namespace llm {
	
	export class ChatCommandMetadata {
	    ticket: string;
	    handoffId: string;
	
	    static createFrom(source: any = {}) {
	        return new ChatCommandMetadata(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.ticket = source["ticket"];
	        this.handoffId = source["handoffId"];
	    }
	}
	export class ChatParams {
	    command?: ChatCommandMetadata;
	    model: string;
	    maxTokens?: number;
	    maxTokensMode?: string;
	    temperature?: number;
	    topP?: number;
	    maxReasoningTokens?: number;
	    reasoningEffort?: string;
	    profileSlug?: string;
	    maxContextMessages?: number;
	    allowAssistantPrefill?: boolean;
	    continueViaUserMessage?: boolean;
	    maxAgenticIterations?: number;
	    responseTimeout?: number;
	    contextWindow?: number;
	    tabType?: string;
	    activeFilePath?: string;
	    surfaceStateJson?: string;
	    surfaceContextJson?: string;
	    surfaceSessionKey?: string;
	    surfaceExecutionId?: string;
	    surfaceId?: string;
	    surfaceType?: string;
	    surfaceTabId?: string;
	
	    static createFrom(source: any = {}) {
	        return new ChatParams(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.command = this.convertValues(source["command"], ChatCommandMetadata);
	        this.model = source["model"];
	        this.maxTokens = source["maxTokens"];
	        this.maxTokensMode = source["maxTokensMode"];
	        this.temperature = source["temperature"];
	        this.topP = source["topP"];
	        this.maxReasoningTokens = source["maxReasoningTokens"];
	        this.reasoningEffort = source["reasoningEffort"];
	        this.profileSlug = source["profileSlug"];
	        this.maxContextMessages = source["maxContextMessages"];
	        this.allowAssistantPrefill = source["allowAssistantPrefill"];
	        this.continueViaUserMessage = source["continueViaUserMessage"];
	        this.maxAgenticIterations = source["maxAgenticIterations"];
	        this.responseTimeout = source["responseTimeout"];
	        this.contextWindow = source["contextWindow"];
	        this.tabType = source["tabType"];
	        this.activeFilePath = source["activeFilePath"];
	        this.surfaceStateJson = source["surfaceStateJson"];
	        this.surfaceContextJson = source["surfaceContextJson"];
	        this.surfaceSessionKey = source["surfaceSessionKey"];
	        this.surfaceExecutionId = source["surfaceExecutionId"];
	        this.surfaceId = source["surfaceId"];
	        this.surfaceType = source["surfaceType"];
	        this.surfaceTabId = source["surfaceTabId"];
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
	export class DebugDumpConfig {
	    Enabled: boolean;
	    DumpRequests: boolean;
	    DumpResponses: boolean;
	    MaxFiles: number;
	    ProfileSlug: string;
	    ConversationID: string;
	    TurnID: string;
	
	    static createFrom(source: any = {}) {
	        return new DebugDumpConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.Enabled = source["Enabled"];
	        this.DumpRequests = source["DumpRequests"];
	        this.DumpResponses = source["DumpResponses"];
	        this.MaxFiles = source["MaxFiles"];
	        this.ProfileSlug = source["ProfileSlug"];
	        this.ConversationID = source["ConversationID"];
	        this.TurnID = source["TurnID"];
	    }
	}
	export class ModelOption {
	    value: string;
	    label: string;
	    catalog?: llmcatalog.Model;
	
	    static createFrom(source: any = {}) {
	        return new ModelOption(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.value = source["value"];
	        this.label = source["label"];
	        this.catalog = this.convertValues(source["catalog"], llmcatalog.Model);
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
	export class ModelCatalog {
	    usesChatGPTPlan: boolean;
	    models: ModelOption[];
	    agent: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ModelCatalog(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.usesChatGPTPlan = source["usesChatGPTPlan"];
	        this.models = this.convertValues(source["models"], ModelOption);
	        this.agent = source["agent"];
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
	
	export class NativeMCPAdapterFallback {
	    Streamer: any;
	
	    static createFrom(source: any = {}) {
	        return new NativeMCPAdapterFallback(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.Streamer = source["Streamer"];
	    }
	}
	export class ProviderConfig {
	    slug?: string;
	    id: string;
	    name: string;
	    type: string;
	    server_profile_id?: string;
	    model_aliases?: Record<string, string>;
	    insecure_http_authorized_url?: string;
	    api_format?: string;
	    base_url: string;
	    model?: string;
	    default_model?: string;
	    is_default?: boolean;
	    timeout?: number;
	    stream_idle_timeout_seconds?: number;
	    headers?: Record<string, string>;
	    credential_pattern?: string;
	    auth_mode?: string;
	    reasoning_content_mode?: string;
	    acp_command?: string;
	    acp_args?: string[];
	    acp_env?: Record<string, string>;
	    acp_credential_env?: Record<string, string>;
	    acp_agent_id?: string;
	
	    static createFrom(source: any = {}) {
	        return new ProviderConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.slug = source["slug"];
	        this.id = source["id"];
	        this.name = source["name"];
	        this.type = source["type"];
	        this.server_profile_id = source["server_profile_id"];
	        this.model_aliases = source["model_aliases"];
	        this.insecure_http_authorized_url = source["insecure_http_authorized_url"];
	        this.api_format = source["api_format"];
	        this.base_url = source["base_url"];
	        this.model = source["model"];
	        this.default_model = source["default_model"];
	        this.is_default = source["is_default"];
	        this.timeout = source["timeout"];
	        this.stream_idle_timeout_seconds = source["stream_idle_timeout_seconds"];
	        this.headers = source["headers"];
	        this.credential_pattern = source["credential_pattern"];
	        this.auth_mode = source["auth_mode"];
	        this.reasoning_content_mode = source["reasoning_content_mode"];
	        this.acp_command = source["acp_command"];
	        this.acp_args = source["acp_args"];
	        this.acp_env = source["acp_env"];
	        this.acp_credential_env = source["acp_credential_env"];
	        this.acp_agent_id = source["acp_agent_id"];
	    }
	}

}

export namespace llmcatalog {
	
	export class Auth {
	    mode: string;
	    required: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Auth(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.mode = source["mode"];
	        this.required = source["required"];
	    }
	}
	export class Voice {
	    id: string;
	    name: string;
	    language?: string;
	
	    static createFrom(source: any = {}) {
	        return new Voice(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.language = source["language"];
	    }
	}
	export class VoiceList {
	    completeness: string;
	    items: Voice[];
	
	    static createFrom(source: any = {}) {
	        return new VoiceList(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.completeness = source["completeness"];
	        this.items = this.convertValues(source["items"], Voice);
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
	export class Exposure {
	    server_profile_id: string;
	    api_format: string;
	    exposed_model_id: string;
	    canonical_model_id: string;
	    capability_overrides?: Record<string, string>;
	    supports_reasoning_budget?: boolean;
	    parameter_overrides?: Record<string, Parameter>;
	    selection_mode?: string;
	    voices?: VoiceList;
	
	    static createFrom(source: any = {}) {
	        return new Exposure(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.server_profile_id = source["server_profile_id"];
	        this.api_format = source["api_format"];
	        this.exposed_model_id = source["exposed_model_id"];
	        this.canonical_model_id = source["canonical_model_id"];
	        this.capability_overrides = source["capability_overrides"];
	        this.supports_reasoning_budget = source["supports_reasoning_budget"];
	        this.parameter_overrides = this.convertValues(source["parameter_overrides"], Parameter, true);
	        this.selection_mode = source["selection_mode"];
	        this.voices = this.convertValues(source["voices"], VoiceList);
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
	export class Parameter {
	    support: string;
	    minimum?: number;
	    maximum?: number;
	    choices?: string[];
	    default?: any;
	
	    static createFrom(source: any = {}) {
	        return new Parameter(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.support = source["support"];
	        this.minimum = source["minimum"];
	        this.maximum = source["maximum"];
	        this.choices = source["choices"];
	        this.default = source["default"];
	    }
	}
	export class Model {
	    id: string;
	    vendor: string;
	    name: string;
	    status: string;
	    capabilities: Record<string, string>;
	    limits?: Record<string, number>;
	    parameters?: Record<string, Parameter>;
	
	    static createFrom(source: any = {}) {
	        return new Model(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.vendor = source["vendor"];
	        this.name = source["name"];
	        this.status = source["status"];
	        this.capabilities = source["capabilities"];
	        this.limits = source["limits"];
	        this.parameters = this.convertValues(source["parameters"], Parameter, true);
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
	export class FieldPolicy {
	    policy: string;
	    default?: any;
	    required?: boolean;
	    choices?: any[];
	
	    static createFrom(source: any = {}) {
	        return new FieldPolicy(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.policy = source["policy"];
	        this.default = source["default"];
	        this.required = source["required"];
	        this.choices = source["choices"];
	    }
	}
	export class Endpoint {
	    path: string;
	
	    static createFrom(source: any = {}) {
	        return new Endpoint(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.path = source["path"];
	    }
	}
	export class Server {
	    id: string;
	    name: string;
	    group: string;
	    provider_family: string;
	    status: string;
	    replaced_by?: string;
	    api_format: string;
	    adapter_id: string;
	    base_url?: string;
	    default_port?: number;
	    auth: Auth;
	    signup_url?: string;
	    api_key_url?: string;
	    default_model_id?: string;
	    endpoints?: Record<string, Endpoint>;
	    fields: Record<string, FieldPolicy>;
	
	    static createFrom(source: any = {}) {
	        return new Server(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.group = source["group"];
	        this.provider_family = source["provider_family"];
	        this.status = source["status"];
	        this.replaced_by = source["replaced_by"];
	        this.api_format = source["api_format"];
	        this.adapter_id = source["adapter_id"];
	        this.base_url = source["base_url"];
	        this.default_port = source["default_port"];
	        this.auth = this.convertValues(source["auth"], Auth);
	        this.signup_url = source["signup_url"];
	        this.api_key_url = source["api_key_url"];
	        this.default_model_id = source["default_model_id"];
	        this.endpoints = this.convertValues(source["endpoints"], Endpoint, true);
	        this.fields = this.convertValues(source["fields"], FieldPolicy, true);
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
	export class Document {
	    schema_version: number;
	    catalog_version: string;
	    updated_at: string;
	    servers: Server[];
	    models: Model[];
	    exposures: Exposure[];
	    chatgpt_reasoning?: Record<string, Parameter>;
	
	    static createFrom(source: any = {}) {
	        return new Document(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.schema_version = source["schema_version"];
	        this.catalog_version = source["catalog_version"];
	        this.updated_at = source["updated_at"];
	        this.servers = this.convertValues(source["servers"], Server);
	        this.models = this.convertValues(source["models"], Model);
	        this.exposures = this.convertValues(source["exposures"], Exposure);
	        this.chatgpt_reasoning = this.convertValues(source["chatgpt_reasoning"], Parameter, true);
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

export namespace logging {
	
	export class Settings {
	    enabled: boolean;
	    path: string;
	    maxMiB: number;
	    backups: number;
	    rotateHours: number;
	
	    static createFrom(source: any = {}) {
	        return new Settings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.path = source["path"];
	        this.maxMiB = source["maxMiB"];
	        this.backups = source["backups"];
	        this.rotateHours = source["rotateHours"];
	    }
	}

}

export namespace mcp {
	
	export class DiscoveryResponseHint {
	    statusCode: number;
	    classification: string;
	    wwwAuthenticate?: string;
	    location?: string;
	    jsonError?: string;
	    bodyTruncated?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new DiscoveryResponseHint(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.statusCode = source["statusCode"];
	        this.classification = source["classification"];
	        this.wwwAuthenticate = source["wwwAuthenticate"];
	        this.location = source["location"];
	        this.jsonError = source["jsonError"];
	        this.bodyTruncated = source["bodyTruncated"];
	    }
	}
	export class MCPPromptArgument {
	    name: string;
	    description: string;
	    required: boolean;
	
	    static createFrom(source: any = {}) {
	        return new MCPPromptArgument(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.description = source["description"];
	        this.required = source["required"];
	    }
	}
	export class MCPPromptInfo {
	    name: string;
	    description: string;
	    arguments: MCPPromptArgument[];
	    serverSlug: string;
	
	    static createFrom(source: any = {}) {
	        return new MCPPromptInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.description = source["description"];
	        this.arguments = this.convertValues(source["arguments"], MCPPromptArgument);
	        this.serverSlug = source["serverSlug"];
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
	export class MCPResourceInfo {
	    uri: string;
	    name: string;
	    description: string;
	    mimeType: string;
	    serverSlug: string;
	
	    static createFrom(source: any = {}) {
	        return new MCPResourceInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.uri = source["uri"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.mimeType = source["mimeType"];
	        this.serverSlug = source["serverSlug"];
	    }
	}
	export class MCPServerLog {
	    id?: string;
	    serverId?: string;
	    slug?: string;
	    // Go type: time
	    timestamp: any;
	    type: string;
	    message?: string;
	    data?: number[];
	    // Go type: time
	    createdAt?: any;
	
	    static createFrom(source: any = {}) {
	        return new MCPServerLog(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.serverId = source["serverId"];
	        this.slug = source["slug"];
	        this.timestamp = this.convertValues(source["timestamp"], null);
	        this.type = source["type"];
	        this.message = source["message"];
	        this.data = source["data"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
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
	export class MCPToolInfo {
	    name: string;
	    fullName: string;
	    description: string;
	    schema: number[];
	    serverSlug: string;
	
	    static createFrom(source: any = {}) {
	        return new MCPToolInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.fullName = source["fullName"];
	        this.description = source["description"];
	        this.schema = source["schema"];
	        this.serverSlug = source["serverSlug"];
	    }
	}
	export class OAuthDiscoveryResult {
	    found: boolean;
	    status: string;
	    protectedResourceFound: boolean;
	    authorizationServerFound: boolean;
	    metadataType?: string;
	    manualCompletionRequired: boolean;
	    authType: string;
	    authUrl: string;
	    tokenUrl: string;
	    scopes: string[];
	    clientId?: string;
	    registrationUrl?: string;
	    resourceName?: string;
	    supportsPkce: boolean;
	    responseHints?: DiscoveryResponseHint[];
	    error?: string;
	
	    static createFrom(source: any = {}) {
	        return new OAuthDiscoveryResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.found = source["found"];
	        this.status = source["status"];
	        this.protectedResourceFound = source["protectedResourceFound"];
	        this.authorizationServerFound = source["authorizationServerFound"];
	        this.metadataType = source["metadataType"];
	        this.manualCompletionRequired = source["manualCompletionRequired"];
	        this.authType = source["authType"];
	        this.authUrl = source["authUrl"];
	        this.tokenUrl = source["tokenUrl"];
	        this.scopes = source["scopes"];
	        this.clientId = source["clientId"];
	        this.registrationUrl = source["registrationUrl"];
	        this.resourceName = source["resourceName"];
	        this.supportsPkce = source["supportsPkce"];
	        this.responseHints = this.convertValues(source["responseHints"], DiscoveryResponseHint);
	        this.error = source["error"];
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
	export class OAuthInventoryItem {
	    id: string;
	    name: string;
	    kind: string;
	    issues: string[];
	
	    static createFrom(source: any = {}) {
	        return new OAuthInventoryItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.kind = source["kind"];
	        this.issues = source["issues"];
	    }
	}
	export class Root {
	    uri: string;
	    name?: string;
	
	    static createFrom(source: any = {}) {
	        return new Root(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.uri = source["uri"];
	        this.name = source["name"];
	    }
	}
	export class ServerConfig {
	    oauth2_client_method?: string;
	    oauth2_token_auth_method?: string;
	    id?: string;
	    user_id?: string;
	    slug?: string;
	    name: string;
	    description?: string;
	    transport: string;
	    command?: string;
	    args?: string[];
	    env?: Record<string, string>;
	    url?: string;
	    auth_type?: string;
	    oauth_managed?: boolean;
	    oauth_authorization_id?: string;
	    oauth2_client_id?: string;
	    oauth2_auth_url?: string;
	    oauth2_token_url?: string;
	    oauth2_scopes?: string[];
	    oauth2_callback_port?: number;
	    oauth2_callback_host?: string;
	    oauth2_registration_url?: string;
	    oauth2_device_auth_url?: string;
	    disable_sse?: boolean;
	    prefer_bridge?: boolean;
	    enabled: boolean;
	    auto_connect: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ServerConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.oauth2_client_method = source["oauth2_client_method"];
	        this.oauth2_token_auth_method = source["oauth2_token_auth_method"];
	        this.id = source["id"];
	        this.user_id = source["user_id"];
	        this.slug = source["slug"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.transport = source["transport"];
	        this.command = source["command"];
	        this.args = source["args"];
	        this.env = source["env"];
	        this.url = source["url"];
	        this.auth_type = source["auth_type"];
	        this.oauth_managed = source["oauth_managed"];
	        this.oauth_authorization_id = source["oauth_authorization_id"];
	        this.oauth2_client_id = source["oauth2_client_id"];
	        this.oauth2_auth_url = source["oauth2_auth_url"];
	        this.oauth2_token_url = source["oauth2_token_url"];
	        this.oauth2_scopes = source["oauth2_scopes"];
	        this.oauth2_callback_port = source["oauth2_callback_port"];
	        this.oauth2_callback_host = source["oauth2_callback_host"];
	        this.oauth2_registration_url = source["oauth2_registration_url"];
	        this.oauth2_device_auth_url = source["oauth2_device_auth_url"];
	        this.disable_sse = source["disable_sse"];
	        this.prefer_bridge = source["prefer_bridge"];
	        this.enabled = source["enabled"];
	        this.auto_connect = source["auto_connect"];
	    }
	}
	export class ServerInfo {
	    id?: string;
	    slug: string;
	    name: string;
	    description?: string;
	    transport: string;
	    status: string;
	    authType?: string;
	    error?: string;
	    toolCount: number;
	    tools: MCPToolInfo[];
	    resourceCount: number;
	    resources: MCPResourceInfo[];
	    promptCount: number;
	    prompts: MCPPromptInfo[];
	    enabled: boolean;
	    autoConnect: boolean;
	    needsReauth: boolean;
	    connectedAt?: string;
	    command?: string;
	    args?: string[];
	    url?: string;
	
	    static createFrom(source: any = {}) {
	        return new ServerInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.slug = source["slug"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.transport = source["transport"];
	        this.status = source["status"];
	        this.authType = source["authType"];
	        this.error = source["error"];
	        this.toolCount = source["toolCount"];
	        this.tools = this.convertValues(source["tools"], MCPToolInfo);
	        this.resourceCount = source["resourceCount"];
	        this.resources = this.convertValues(source["resources"], MCPResourceInfo);
	        this.promptCount = source["promptCount"];
	        this.prompts = this.convertValues(source["prompts"], MCPPromptInfo);
	        this.enabled = source["enabled"];
	        this.autoConnect = source["autoConnect"];
	        this.needsReauth = source["needsReauth"];
	        this.connectedAt = source["connectedAt"];
	        this.command = source["command"];
	        this.args = source["args"];
	        this.url = source["url"];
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

export namespace memory {
	
	export class Filter {
	    query?: string;
	    loadPolicies?: string[];
	    kinds?: string[];
	    scopes?: string[];
	    tags?: string[];
	    includeArchived?: boolean;
	    limit?: number;
	    offset?: number;
	
	    static createFrom(source: any = {}) {
	        return new Filter(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.query = source["query"];
	        this.loadPolicies = source["loadPolicies"];
	        this.kinds = source["kinds"];
	        this.scopes = source["scopes"];
	        this.tags = source["tags"];
	        this.includeArchived = source["includeArchived"];
	        this.limit = source["limit"];
	        this.offset = source["offset"];
	    }
	}
	export class ListResult {
	    records: database.MemoryRecord[];
	    total: number;
	
	    static createFrom(source: any = {}) {
	        return new ListResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.records = this.convertValues(source["records"], database.MemoryRecord);
	        this.total = source["total"];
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
	export class PolicySummary {
	    core: number;
	    pinned: number;
	    auto: number;
	    retrievable: number;
	    archived: number;
	    total: number;
	
	    static createFrom(source: any = {}) {
	        return new PolicySummary(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.core = source["core"];
	        this.pinned = source["pinned"];
	        this.auto = source["auto"];
	        this.retrievable = source["retrievable"];
	        this.archived = source["archived"];
	        this.total = source["total"];
	    }
	}
	export class RecordInput {
	    content: string;
	    summary?: string;
	    loadPolicy?: string;
	    kind?: string;
	    scope?: string;
	    scopeRef?: string;
	    tags?: string[];
	    importance?: number;
	    confidence?: number;
	    sourceType?: string;
	    sourceId?: string;
	    // Go type: time
	    expiresAt?: any;
	
	    static createFrom(source: any = {}) {
	        return new RecordInput(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.content = source["content"];
	        this.summary = source["summary"];
	        this.loadPolicy = source["loadPolicy"];
	        this.kind = source["kind"];
	        this.scope = source["scope"];
	        this.scopeRef = source["scopeRef"];
	        this.tags = source["tags"];
	        this.importance = source["importance"];
	        this.confidence = source["confidence"];
	        this.sourceType = source["sourceType"];
	        this.sourceId = source["sourceId"];
	        this.expiresAt = this.convertValues(source["expiresAt"], null);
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

export namespace oauthflow {
	
	export class Summary {
	    id: string;
	    integration: string;
	    state: string;
	    email?: string;
	    hasRefreshToken: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Summary(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.integration = source["integration"];
	        this.state = source["state"];
	        this.email = source["email"];
	        this.hasRefreshToken = source["hasRefreshToken"];
	    }
	}

}

export namespace plugincatalog {
	
	export class Entry {
	    gitRef?: string;
	    gitSha?: string;
	    gitSubdir?: string;
	    products?: string[];
	    category?: string;
	    authentication?: string;
	    installation?: string;
	    name: string;
	    description?: string;
	    version?: string;
	    author?: string;
	    license?: string;
	    path?: string;
	    sourceKind: string;
	    diagnostic?: string;
	
	    static createFrom(source: any = {}) {
	        return new Entry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.gitRef = source["gitRef"];
	        this.gitSha = source["gitSha"];
	        this.gitSubdir = source["gitSubdir"];
	        this.products = source["products"];
	        this.category = source["category"];
	        this.authentication = source["authentication"];
	        this.installation = source["installation"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.version = source["version"];
	        this.author = source["author"];
	        this.license = source["license"];
	        this.path = source["path"];
	        this.sourceKind = source["sourceKind"];
	        this.diagnostic = source["diagnostic"];
	    }
	}
	export class Index {
	    format: string;
	    name: string;
	    entries: Entry[];
	
	    static createFrom(source: any = {}) {
	        return new Index(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.format = source["format"];
	        this.name = source["name"];
	        this.entries = this.convertValues(source["entries"], Entry);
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

export namespace plugins {
	
	export class BuilderOption {
	    entry?: string;
	    unavailableReason?: string;
	    slug: string;
	    name: string;
	    description?: string;
	    type?: string;
	
	    static createFrom(source: any = {}) {
	        return new BuilderOption(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.entry = source["entry"];
	        this.unavailableReason = source["unavailableReason"];
	        this.slug = source["slug"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.type = source["type"];
	    }
	}
	export class BuilderTaskList {
	    id: string;
	    key: string;
	    includeTasks: boolean;
	
	    static createFrom(source: any = {}) {
	        return new BuilderTaskList(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.key = source["key"];
	        this.includeTasks = source["includeTasks"];
	    }
	}
	export class BuilderRequest {
	    sourceComponents?: string[];
	    contextRules?: Record<string, string>;
	    mcpDistributionTokens?: Record<string, string>;
	    mcpServers?: string[];
	    description?: string;
	    providers?: string[];
	    jobs?: string[];
	    profiles?: string[];
	    skills?: string[];
	    name: string;
	    version: string;
	    tasklists: BuilderTaskList[];
	
	    static createFrom(source: any = {}) {
	        return new BuilderRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.sourceComponents = source["sourceComponents"];
	        this.contextRules = source["contextRules"];
	        this.mcpDistributionTokens = source["mcpDistributionTokens"];
	        this.mcpServers = source["mcpServers"];
	        this.description = source["description"];
	        this.providers = source["providers"];
	        this.jobs = source["jobs"];
	        this.profiles = source["profiles"];
	        this.skills = source["skills"];
	        this.name = source["name"];
	        this.version = source["version"];
	        this.tasklists = this.convertValues(source["tasklists"], BuilderTaskList);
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
	export class BuilderProject {
	    id: string;
	    revision: number;
	    selection: BuilderRequest;
	
	    static createFrom(source: any = {}) {
	        return new BuilderProject(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.revision = source["revision"];
	        this.selection = this.convertValues(source["selection"], BuilderRequest);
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
	
	export class BuilderResourceCatalog {
	    names: string[];
	    partial: boolean;
	
	    static createFrom(source: any = {}) {
	        return new BuilderResourceCatalog(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.names = source["names"];
	        this.partial = source["partial"];
	    }
	}
	export class BuilderSourceCatalog {
	    options: BuilderOption[];
	    partial: boolean;
	
	    static createFrom(source: any = {}) {
	        return new BuilderSourceCatalog(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.options = this.convertValues(source["options"], BuilderOption);
	        this.partial = source["partial"];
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
	
	export class Component {
	    builderClient?: string;
	    sharedJobId?: string;
	    jobContinuationAuthorized?: boolean;
	    profileReuseToken?: string;
	    profileConsumers?: string[];
	    templateConsumers?: string[];
	    templateReview?: string;
	    mcpOAuthReview?: string;
	    mcpRequestedOAuth?: portability.MCPServerExport;
	    mcpPreviousEndpoint?: string;
	    mcpTransportReview?: string;
	    mcpExistingTransport?: string;
	    mcpExistingSlug?: string;
	    mcpChangedFields?: string[];
	    mcpPluginConsumers?: string[];
	    mcpJobConsumers?: string[];
	    mcpProfileConsumers?: string[];
	    mcpReviewIncomplete?: boolean;
	    replacementBlocker?: string;
	    inheritedConversations?: string[];
	    acpConversations?: string[];
	    providerChangedFields?: string[];
	    canTransferProvider?: boolean;
	    skillConsumers?: string[];
	    skillReuseToken?: string;
	    preserveServer?: boolean;
	    mcpRevision?: string;
	    providerRevision?: string;
	    hookGeneration?: string;
	    hookScript?: string;
	    agentProblemField?: string;
	    agentInstructions?: string;
	    agentTools?: string[];
	    canCreateChatGPT?: boolean;
	    missingAllowlist?: string;
	    retainsSkillSelection?: boolean;
	    pendingSkill?: string;
	    pendingProvider?: string;
	    missingProvider?: string;
	    profileDefinition?: string;
	    processArgs?: string[];
	    tool?: string;
	    jobMaxRunsPerHour?: number;
	    jobTriggers?: jobs.Trigger[];
	    requestsShell?: boolean;
	    editedServer?: string;
	    requiresAuthentication?: boolean;
	    endpoint?: string;
	    active: boolean;
	    slug?: string;
	    key: string;
	    kind: string;
	    name: string;
	    entry: string;
	    reason?: string;
	    transport?: string;
	
	    static createFrom(source: any = {}) {
	        return new Component(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.builderClient = source["builderClient"];
	        this.sharedJobId = source["sharedJobId"];
	        this.jobContinuationAuthorized = source["jobContinuationAuthorized"];
	        this.profileReuseToken = source["profileReuseToken"];
	        this.profileConsumers = source["profileConsumers"];
	        this.templateConsumers = source["templateConsumers"];
	        this.templateReview = source["templateReview"];
	        this.mcpOAuthReview = source["mcpOAuthReview"];
	        this.mcpRequestedOAuth = this.convertValues(source["mcpRequestedOAuth"], portability.MCPServerExport);
	        this.mcpPreviousEndpoint = source["mcpPreviousEndpoint"];
	        this.mcpTransportReview = source["mcpTransportReview"];
	        this.mcpExistingTransport = source["mcpExistingTransport"];
	        this.mcpExistingSlug = source["mcpExistingSlug"];
	        this.mcpChangedFields = source["mcpChangedFields"];
	        this.mcpPluginConsumers = source["mcpPluginConsumers"];
	        this.mcpJobConsumers = source["mcpJobConsumers"];
	        this.mcpProfileConsumers = source["mcpProfileConsumers"];
	        this.mcpReviewIncomplete = source["mcpReviewIncomplete"];
	        this.replacementBlocker = source["replacementBlocker"];
	        this.inheritedConversations = source["inheritedConversations"];
	        this.acpConversations = source["acpConversations"];
	        this.providerChangedFields = source["providerChangedFields"];
	        this.canTransferProvider = source["canTransferProvider"];
	        this.skillConsumers = source["skillConsumers"];
	        this.skillReuseToken = source["skillReuseToken"];
	        this.preserveServer = source["preserveServer"];
	        this.mcpRevision = source["mcpRevision"];
	        this.providerRevision = source["providerRevision"];
	        this.hookGeneration = source["hookGeneration"];
	        this.hookScript = source["hookScript"];
	        this.agentProblemField = source["agentProblemField"];
	        this.agentInstructions = source["agentInstructions"];
	        this.agentTools = source["agentTools"];
	        this.canCreateChatGPT = source["canCreateChatGPT"];
	        this.missingAllowlist = source["missingAllowlist"];
	        this.retainsSkillSelection = source["retainsSkillSelection"];
	        this.pendingSkill = source["pendingSkill"];
	        this.pendingProvider = source["pendingProvider"];
	        this.missingProvider = source["missingProvider"];
	        this.profileDefinition = source["profileDefinition"];
	        this.processArgs = source["processArgs"];
	        this.tool = source["tool"];
	        this.jobMaxRunsPerHour = source["jobMaxRunsPerHour"];
	        this.jobTriggers = this.convertValues(source["jobTriggers"], jobs.Trigger);
	        this.requestsShell = source["requestsShell"];
	        this.editedServer = source["editedServer"];
	        this.requiresAuthentication = source["requiresAuthentication"];
	        this.endpoint = source["endpoint"];
	        this.active = source["active"];
	        this.slug = source["slug"];
	        this.key = source["key"];
	        this.kind = source["kind"];
	        this.name = source["name"];
	        this.entry = source["entry"];
	        this.reason = source["reason"];
	        this.transport = source["transport"];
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
	export class ProviderRemovalItem {
	    acpConversations?: string[];
	    inheritedConversations?: string[];
	    version: string;
	    preserve: boolean;
	    consumers: string[];
	
	    static createFrom(source: any = {}) {
	        return new ProviderRemovalItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.acpConversations = source["acpConversations"];
	        this.inheritedConversations = source["inheritedConversations"];
	        this.version = source["version"];
	        this.preserve = source["preserve"];
	        this.consumers = source["consumers"];
	    }
	}
	export class ProviderReplacementReview {
	    providerId: string;
	    acpConversations?: string[];
	    inheritedConversations?: string[];
	    current: string;
	    candidate: string;
	    consumers: string[];
	    token: string;
	
	    static createFrom(source: any = {}) {
	        return new ProviderReplacementReview(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.providerId = source["providerId"];
	        this.acpConversations = source["acpConversations"];
	        this.inheritedConversations = source["inheritedConversations"];
	        this.current = source["current"];
	        this.candidate = source["candidate"];
	        this.consumers = source["consumers"];
	        this.token = source["token"];
	    }
	}
	export class ProviderSourceReview {
	    acpConversations?: string[];
	    inheritedConversations?: string[];
	    from: string;
	    to: string;
	    consumers: string[];
	    token: string;
	
	    static createFrom(source: any = {}) {
	        return new ProviderSourceReview(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.acpConversations = source["acpConversations"];
	        this.inheritedConversations = source["inheritedConversations"];
	        this.from = source["from"];
	        this.to = source["to"];
	        this.consumers = source["consumers"];
	        this.token = source["token"];
	    }
	}
	export class Repository {
	    id: string;
	    origin: string;
	    revision: string;
	    // Go type: time
	    updated: any;
	    indices: plugincatalog.Index[];
	
	    static createFrom(source: any = {}) {
	        return new Repository(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.origin = source["origin"];
	        this.revision = source["revision"];
	        this.updated = this.convertValues(source["updated"], null);
	        this.indices = this.convertValues(source["indices"], plugincatalog.Index);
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

export namespace portability {
	
	export class ContentExportOptions {
	    includeTimestamps: boolean;
	    includeReasoning: boolean;
	    includeMetadata: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ContentExportOptions(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.includeTimestamps = source["includeTimestamps"];
	        this.includeReasoning = source["includeReasoning"];
	        this.includeMetadata = source["includeMetadata"];
	    }
	}
	export class ExportRequest {
	    all: boolean;
	    explicitSelection?: boolean;
	    conversationIds?: string[];
	    providerIds?: string[];
	    profileSlugs?: string[];
	    skillSlugs?: string[];
	    allowlistSlugs?: string[];
	    mcpServerSlugs?: string[];
	    jobIds?: string[];
	    taskListIds?: string[];
	    memoryRecordIds?: string[];
	    commandLayerIds?: string[];
	    channelNames?: string[];
	    includeContacts: boolean;
	    includeWorkspace: boolean;
	    includeCommandLayers: boolean;
	    includeAudio: boolean;
	    includeCredentials: boolean;
	    credentialExportPassword?: string;
	    outputFormat?: string;
	    includeTimestamps?: boolean;
	    includeReasoning?: boolean;
	    includeMetadata?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ExportRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.all = source["all"];
	        this.explicitSelection = source["explicitSelection"];
	        this.conversationIds = source["conversationIds"];
	        this.providerIds = source["providerIds"];
	        this.profileSlugs = source["profileSlugs"];
	        this.skillSlugs = source["skillSlugs"];
	        this.allowlistSlugs = source["allowlistSlugs"];
	        this.mcpServerSlugs = source["mcpServerSlugs"];
	        this.jobIds = source["jobIds"];
	        this.taskListIds = source["taskListIds"];
	        this.memoryRecordIds = source["memoryRecordIds"];
	        this.commandLayerIds = source["commandLayerIds"];
	        this.channelNames = source["channelNames"];
	        this.includeContacts = source["includeContacts"];
	        this.includeWorkspace = source["includeWorkspace"];
	        this.includeCommandLayers = source["includeCommandLayers"];
	        this.includeAudio = source["includeAudio"];
	        this.includeCredentials = source["includeCredentials"];
	        this.credentialExportPassword = source["credentialExportPassword"];
	        this.outputFormat = source["outputFormat"];
	        this.includeTimestamps = source["includeTimestamps"];
	        this.includeReasoning = source["includeReasoning"];
	        this.includeMetadata = source["includeMetadata"];
	    }
	}
	export class LocalizedMessage {
	    code: string;
	    params?: Record<string, string>;
	    message: string;
	
	    static createFrom(source: any = {}) {
	        return new LocalizedMessage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.code = source["code"];
	        this.params = source["params"];
	        this.message = source["message"];
	    }
	}
	export class ImportConflict {
	    resourceType: string;
	    identifier: string;
	    reason: LocalizedMessage;
	    supportedStrategies?: string[];
	
	    static createFrom(source: any = {}) {
	        return new ImportConflict(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.resourceType = source["resourceType"];
	        this.identifier = source["identifier"];
	        this.reason = this.convertValues(source["reason"], LocalizedMessage);
	        this.supportedStrategies = source["supportedStrategies"];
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
	export class ImportAnalysis {
	    version: number;
	    appVersion?: string;
	    conversationCount: number;
	    messageCount: number;
	    providerCount: number;
	    mcpServerCount: number;
	    taskListCount: number;
	    taskCount: number;
	    taskNoteCount: number;
	    memoryRecordCount: number;
	    commandLayerCount: number;
	    includesCredentials: boolean;
	    requiresCredentialPassword: boolean;
	    credentialCount: number;
	    conflictCount: number;
	    conversationConflicts?: ImportConflict[];
	    providerConflicts?: ImportConflict[];
	    mcpServerConflicts?: ImportConflict[];
	    taskListConflicts?: ImportConflict[];
	    credentialConflicts?: ImportConflict[];
	    unsupportedResourceTypes?: string[];
	    warnings?: LocalizedMessage[];
	    credentialAnalysisError?: string;
	
	    static createFrom(source: any = {}) {
	        return new ImportAnalysis(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.version = source["version"];
	        this.appVersion = source["appVersion"];
	        this.conversationCount = source["conversationCount"];
	        this.messageCount = source["messageCount"];
	        this.providerCount = source["providerCount"];
	        this.mcpServerCount = source["mcpServerCount"];
	        this.taskListCount = source["taskListCount"];
	        this.taskCount = source["taskCount"];
	        this.taskNoteCount = source["taskNoteCount"];
	        this.memoryRecordCount = source["memoryRecordCount"];
	        this.commandLayerCount = source["commandLayerCount"];
	        this.includesCredentials = source["includesCredentials"];
	        this.requiresCredentialPassword = source["requiresCredentialPassword"];
	        this.credentialCount = source["credentialCount"];
	        this.conflictCount = source["conflictCount"];
	        this.conversationConflicts = this.convertValues(source["conversationConflicts"], ImportConflict);
	        this.providerConflicts = this.convertValues(source["providerConflicts"], ImportConflict);
	        this.mcpServerConflicts = this.convertValues(source["mcpServerConflicts"], ImportConflict);
	        this.taskListConflicts = this.convertValues(source["taskListConflicts"], ImportConflict);
	        this.credentialConflicts = this.convertValues(source["credentialConflicts"], ImportConflict);
	        this.unsupportedResourceTypes = source["unsupportedResourceTypes"];
	        this.warnings = this.convertValues(source["warnings"], LocalizedMessage);
	        this.credentialAnalysisError = source["credentialAnalysisError"];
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
	
	export class ImportResolution {
	    resourceType: string;
	    identifier: string;
	    strategy: string;
	    renameValue?: string;
	
	    static createFrom(source: any = {}) {
	        return new ImportResolution(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.resourceType = source["resourceType"];
	        this.identifier = source["identifier"];
	        this.strategy = source["strategy"];
	        this.renameValue = source["renameValue"];
	    }
	}
	export class ImportRequest {
	    jsonData: string;
	    credentialExportPassword?: string;
	    resolutions?: ImportResolution[];
	
	    static createFrom(source: any = {}) {
	        return new ImportRequest(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.jsonData = source["jsonData"];
	        this.credentialExportPassword = source["credentialExportPassword"];
	        this.resolutions = this.convertValues(source["resolutions"], ImportResolution);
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
	
	export class ImportResult {
	    success: boolean;
	    imported: number;
	    skipped: number;
	    failed: number;
	    skippedEmptyConversations: number;
	    skippedConversationConflict: number;
	    skippedProviderConflict: number;
	    skippedMcpServerConflict: number;
	    skippedTaskListConflict: number;
	    skippedCredentialConflict: number;
	    skippedOther: number;
	    unsupportedResourceTypes?: string[];
	    warnings?: LocalizedMessage[];
	    errors?: LocalizedMessage[];
	    message: string;
	
	    static createFrom(source: any = {}) {
	        return new ImportResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.success = source["success"];
	        this.imported = source["imported"];
	        this.skipped = source["skipped"];
	        this.failed = source["failed"];
	        this.skippedEmptyConversations = source["skippedEmptyConversations"];
	        this.skippedConversationConflict = source["skippedConversationConflict"];
	        this.skippedProviderConflict = source["skippedProviderConflict"];
	        this.skippedMcpServerConflict = source["skippedMcpServerConflict"];
	        this.skippedTaskListConflict = source["skippedTaskListConflict"];
	        this.skippedCredentialConflict = source["skippedCredentialConflict"];
	        this.skippedOther = source["skippedOther"];
	        this.unsupportedResourceTypes = source["unsupportedResourceTypes"];
	        this.warnings = this.convertValues(source["warnings"], LocalizedMessage);
	        this.errors = this.convertValues(source["errors"], LocalizedMessage);
	        this.message = source["message"];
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
	
	export class MCPServerExport {
	    id?: string;
	    slug: string;
	    name: string;
	    description?: string;
	    transport: string;
	    command?: string;
	    args?: string[];
	    env?: Record<string, string>;
	    url?: string;
	    authType?: string;
	    oauth2ClientId?: string;
	    oauth2AuthUrl?: string;
	    oauth2TokenUrl?: string;
	    oauth2Scopes?: string[];
	    oauth2CallbackPort?: number;
	    oauth2CallbackHost?: string;
	    oauth2RegistrationUrl?: string;
	    oauth2DeviceAuthUrl?: string;
	    disableSse?: boolean;
	    preferBridge?: boolean;
	    enabled: boolean;
	    autoConnect: boolean;
	    // Go type: time
	    createdAt?: any;
	
	    static createFrom(source: any = {}) {
	        return new MCPServerExport(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.slug = source["slug"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.transport = source["transport"];
	        this.command = source["command"];
	        this.args = source["args"];
	        this.env = source["env"];
	        this.url = source["url"];
	        this.authType = source["authType"];
	        this.oauth2ClientId = source["oauth2ClientId"];
	        this.oauth2AuthUrl = source["oauth2AuthUrl"];
	        this.oauth2TokenUrl = source["oauth2TokenUrl"];
	        this.oauth2Scopes = source["oauth2Scopes"];
	        this.oauth2CallbackPort = source["oauth2CallbackPort"];
	        this.oauth2CallbackHost = source["oauth2CallbackHost"];
	        this.oauth2RegistrationUrl = source["oauth2RegistrationUrl"];
	        this.oauth2DeviceAuthUrl = source["oauth2DeviceAuthUrl"];
	        this.disableSse = source["disableSse"];
	        this.preferBridge = source["preferBridge"];
	        this.enabled = source["enabled"];
	        this.autoConnect = source["autoConnect"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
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

export namespace profileaccess {
	
	export class JobGrantState {
	    jobId: string;
	    jobSlug: string;
	    jobName: string;
	    profileExpression: string;
	    fingerprint: string;
	    dynamic: boolean;
	    grants: jobprofilegrant.Grant[];
	
	    static createFrom(source: any = {}) {
	        return new JobGrantState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.jobId = source["jobId"];
	        this.jobSlug = source["jobSlug"];
	        this.jobName = source["jobName"];
	        this.profileExpression = source["profileExpression"];
	        this.fingerprint = source["fingerprint"];
	        this.dynamic = source["dynamic"];
	        this.grants = this.convertValues(source["grants"], jobprofilegrant.Grant);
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

export namespace profiles {
	
	export class MediaSupport {
	    audio?: boolean;
	    image?: boolean;
	    document?: boolean;
	    video?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new MediaSupport(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.audio = source["audio"];
	        this.image = source["image"];
	        this.document = source["document"];
	        this.video = source["video"];
	    }
	}
	export class ContextProviderProfileConfig {
	    enabled?: boolean;
	    budget?: number;
	    settings?: Record<string, any>;
	
	    static createFrom(source: any = {}) {
	        return new ContextProviderProfileConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.budget = source["budget"];
	        this.settings = source["settings"];
	    }
	}
	export class ChannelsConfig {
	    response_mode?: string;
	
	    static createFrom(source: any = {}) {
	        return new ChannelsConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.response_mode = source["response_mode"];
	    }
	}
	export class TriggerConfig {
	    type: string;
	    enabled: boolean;
	    auto_stop?: boolean;
	    hotkey?: string;
	    hotkey_global?: boolean;
	    hotkey_bring_to_front?: boolean;
	    wakeword_keyword?: string;
	    wakeword_provider?: string;
	    wakeword_sensitivity?: number;
	    vad_silence_threshold?: number;
	    vad_silence_duration?: number;
	    vad_activity_threshold?: number;
	    vad_activity_duration?: number;
	
	    static createFrom(source: any = {}) {
	        return new TriggerConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.type = source["type"];
	        this.enabled = source["enabled"];
	        this.auto_stop = source["auto_stop"];
	        this.hotkey = source["hotkey"];
	        this.hotkey_global = source["hotkey_global"];
	        this.hotkey_bring_to_front = source["hotkey_bring_to_front"];
	        this.wakeword_keyword = source["wakeword_keyword"];
	        this.wakeword_provider = source["wakeword_provider"];
	        this.wakeword_sensitivity = source["wakeword_sensitivity"];
	        this.vad_silence_threshold = source["vad_silence_threshold"];
	        this.vad_silence_duration = source["vad_silence_duration"];
	        this.vad_activity_threshold = source["vad_activity_threshold"];
	        this.vad_activity_duration = source["vad_activity_duration"];
	    }
	}
	export class InputConfig {
	    enabled: boolean;
	    stt_provider: string;
	    llm_provider_id?: string;
	    stt_model?: string;
	    language: string;
	    feedback_sounds: boolean;
	    triggers?: TriggerConfig[];
	
	    static createFrom(source: any = {}) {
	        return new InputConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.stt_provider = source["stt_provider"];
	        this.llm_provider_id = source["llm_provider_id"];
	        this.stt_model = source["stt_model"];
	        this.language = source["language"];
	        this.feedback_sounds = source["feedback_sounds"];
	        this.triggers = this.convertValues(source["triggers"], TriggerConfig);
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
	export class VoiceRoleConfig {
	    enabled: boolean;
	    provider: string;
	    llm_provider_id?: string;
	    voice_id?: string;
	    model?: string;
	    selection_mode?: string;
	    rate: number;
	    pitch: number;
	    volume: number;
	
	    static createFrom(source: any = {}) {
	        return new VoiceRoleConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.provider = source["provider"];
	        this.llm_provider_id = source["llm_provider_id"];
	        this.voice_id = source["voice_id"];
	        this.model = source["model"];
	        this.selection_mode = source["selection_mode"];
	        this.rate = source["rate"];
	        this.pitch = source["pitch"];
	        this.volume = source["volume"];
	    }
	}
	export class VoiceConfig {
	    assistant: VoiceRoleConfig;
	    user: VoiceRoleConfig;
	    system: VoiceRoleConfig;
	
	    static createFrom(source: any = {}) {
	        return new VoiceConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.assistant = this.convertValues(source["assistant"], VoiceRoleConfig);
	        this.user = this.convertValues(source["user"], VoiceRoleConfig);
	        this.system = this.convertValues(source["system"], VoiceRoleConfig);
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
	export class ChatDebugConfig {
	    enabled: boolean;
	    dump_requests: boolean;
	    dump_responses: boolean;
	    max_files: number;
	
	    static createFrom(source: any = {}) {
	        return new ChatDebugConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.dump_requests = source["dump_requests"];
	        this.dump_responses = source["dump_responses"];
	        this.max_files = source["max_files"];
	    }
	}
	export class PromptCacheConfig {
	    enabled?: boolean;
	    provider_hints?: boolean;
	    explicit_cache_control?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new PromptCacheConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.provider_hints = source["provider_hints"];
	        this.explicit_cache_control = source["explicit_cache_control"];
	    }
	}
	export class ChatConfig {
	    llm_provider: string;
	    model?: string;
	    temperature?: number;
	    max_tokens?: number;
	    max_tokens_mode?: string;
	    context_window?: number;
	    max_context_messages?: number;
	    min_context_messages?: number;
	    top_p?: number;
	    response_timeout: number;
	    max_reasoning_tokens?: number;
	    reasoning_effort?: string;
	    enabled_tools: string[];
	    tool_policy?: Record<string, string>;
	    tool_policy_default?: string;
	    enabled_skills: string[];
	    disable_tools?: boolean;
	    disable_skills?: boolean;
	    disable_on_demand_skills?: boolean;
	    command_allowlist?: string;
	    native_mcp?: boolean;
	    tool_schema_budget_bytes?: number;
	    preferred_tool_packages?: string[];
	    max_agentic_iterations?: number;
	    rate_limit_enabled?: boolean;
	    rate_limit_rpm?: number;
	    rate_limit_burst?: number;
	    streaming_recovery_enabled?: boolean;
	    streaming_recovery_max_attempts?: number;
	    streaming_recovery_show_continue?: boolean;
	    prompt_cache?: PromptCacheConfig;
	    debug?: ChatDebugConfig;
	
	    static createFrom(source: any = {}) {
	        return new ChatConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.llm_provider = source["llm_provider"];
	        this.model = source["model"];
	        this.temperature = source["temperature"];
	        this.max_tokens = source["max_tokens"];
	        this.max_tokens_mode = source["max_tokens_mode"];
	        this.context_window = source["context_window"];
	        this.max_context_messages = source["max_context_messages"];
	        this.min_context_messages = source["min_context_messages"];
	        this.top_p = source["top_p"];
	        this.response_timeout = source["response_timeout"];
	        this.max_reasoning_tokens = source["max_reasoning_tokens"];
	        this.reasoning_effort = source["reasoning_effort"];
	        this.enabled_tools = source["enabled_tools"];
	        this.tool_policy = source["tool_policy"];
	        this.tool_policy_default = source["tool_policy_default"];
	        this.enabled_skills = source["enabled_skills"];
	        this.disable_tools = source["disable_tools"];
	        this.disable_skills = source["disable_skills"];
	        this.disable_on_demand_skills = source["disable_on_demand_skills"];
	        this.command_allowlist = source["command_allowlist"];
	        this.native_mcp = source["native_mcp"];
	        this.tool_schema_budget_bytes = source["tool_schema_budget_bytes"];
	        this.preferred_tool_packages = source["preferred_tool_packages"];
	        this.max_agentic_iterations = source["max_agentic_iterations"];
	        this.rate_limit_enabled = source["rate_limit_enabled"];
	        this.rate_limit_rpm = source["rate_limit_rpm"];
	        this.rate_limit_burst = source["rate_limit_burst"];
	        this.streaming_recovery_enabled = source["streaming_recovery_enabled"];
	        this.streaming_recovery_max_attempts = source["streaming_recovery_max_attempts"];
	        this.streaming_recovery_show_continue = source["streaming_recovery_show_continue"];
	        this.prompt_cache = this.convertValues(source["prompt_cache"], PromptCacheConfig);
	        this.debug = this.convertValues(source["debug"], ChatDebugConfig);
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
	export class Profile {
	    _builtin_version?: string;
	    name: string;
	    description?: string;
	    icon?: string;
	    active?: boolean;
	    chat: ChatConfig;
	    voice: VoiceConfig;
	    input: InputConfig;
	    channels?: ChannelsConfig;
	    context_providers?: Record<string, ContextProviderProfileConfig>;
	    media_support?: MediaSupport;
	
	    static createFrom(source: any = {}) {
	        return new Profile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this._builtin_version = source["_builtin_version"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.icon = source["icon"];
	        this.active = source["active"];
	        this.chat = this.convertValues(source["chat"], ChatConfig);
	        this.voice = this.convertValues(source["voice"], VoiceConfig);
	        this.input = this.convertValues(source["input"], InputConfig);
	        this.channels = this.convertValues(source["channels"], ChannelsConfig);
	        this.context_providers = this.convertValues(source["context_providers"], ContextProviderProfileConfig, true);
	        this.media_support = this.convertValues(source["media_support"], MediaSupport);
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
	export class ActiveProfile {
	    profile?: Profile;
	    slug: string;
	
	    static createFrom(source: any = {}) {
	        return new ActiveProfile(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.profile = this.convertValues(source["profile"], Profile);
	        this.slug = source["slug"];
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
	
	
	
	
	
	
	
	export class ProfileOrigin {
	    skills?: string[];
	    slug: string;
	    name: string;
	
	    static createFrom(source: any = {}) {
	        return new ProfileOrigin(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.skills = source["skills"];
	        this.slug = source["slug"];
	        this.name = source["name"];
	    }
	}
	export class ProfileInfo {
	    aliases?: string[];
	    origins?: ProfileOrigin[];
	    name: string;
	    slug: string;
	    description: string;
	    icon: string;
	    source: string;
	    builtin: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ProfileInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.aliases = source["aliases"];
	        this.origins = this.convertValues(source["origins"], ProfileOrigin);
	        this.name = source["name"];
	        this.slug = source["slug"];
	        this.description = source["description"];
	        this.icon = source["icon"];
	        this.source = source["source"];
	        this.builtin = source["builtin"];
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

export namespace skills {
	
	export class SelectionGrant {
	    Files: string[];
	
	    static createFrom(source: any = {}) {
	        return new SelectionGrant(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.Files = source["Files"];
	    }
	}
	export class MCPToolDef {
	    name: string;
	    description?: string;
	
	    static createFrom(source: any = {}) {
	        return new MCPToolDef(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.description = source["description"];
	    }
	}
	export class MCPServerConfig {
	    command?: string;
	    args?: string[];
	    env?: Record<string, string>;
	
	    static createFrom(source: any = {}) {
	        return new MCPServerConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.command = source["command"];
	        this.args = source["args"];
	        this.env = source["env"];
	    }
	}
	export class MCPConfig {
	    // Go type: MCPServerConfig
	    server?: any;
	    tools?: MCPToolDef[];
	
	    static createFrom(source: any = {}) {
	        return new MCPConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.server = this.convertValues(source["server"], null);
	        this.tools = this.convertValues(source["tools"], MCPToolDef);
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
	export class DependenciesConfig {
	    npm?: string[];
	    pip?: string[];
	    commands?: string[];
	    skills?: string[];
	
	    static createFrom(source: any = {}) {
	        return new DependenciesConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.npm = source["npm"];
	        this.pip = source["pip"];
	        this.commands = source["commands"];
	        this.skills = source["skills"];
	    }
	}
	export class TriggerFilter {
	    tools?: string[];
	    files?: string[];
	
	    static createFrom(source: any = {}) {
	        return new TriggerFilter(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.tools = source["tools"];
	        this.files = source["files"];
	    }
	}
	export class TriggerConfig {
	    events?: string[];
	    // Go type: TriggerFilter
	    filters?: any;
	    priority?: number;
	
	    static createFrom(source: any = {}) {
	        return new TriggerConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.events = source["events"];
	        this.filters = this.convertValues(source["filters"], null);
	        this.priority = source["priority"];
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
	export class ModelConfig {
	    preferred?: string;
	    fallback?: string;
	    temperature?: number;
	    maxTokens?: number;
	
	    static createFrom(source: any = {}) {
	        return new ModelConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.preferred = source["preferred"];
	        this.fallback = source["fallback"];
	        this.temperature = source["temperature"];
	        this.maxTokens = source["maxTokens"];
	    }
	}
	export class InteractiveConf {
	    confirmDestructive?: boolean;
	    showProgress?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new InteractiveConf(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.confirmDestructive = source["confirmDestructive"];
	        this.showProgress = source["showProgress"];
	    }
	}
	export class CacheConfig {
	    enabled?: boolean;
	    ttlSeconds?: number;
	    keyFields?: string[];
	
	    static createFrom(source: any = {}) {
	        return new CacheConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.enabled = source["enabled"];
	        this.ttlSeconds = source["ttlSeconds"];
	        this.keyFields = source["keyFields"];
	    }
	}
	export class RetryConfig {
	    maxAttempts?: number;
	    backoffMs?: number;
	
	    static createFrom(source: any = {}) {
	        return new RetryConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.maxAttempts = source["maxAttempts"];
	        this.backoffMs = source["backoffMs"];
	    }
	}
	export class BehaviorConfig {
	    timeout?: number;
	    // Go type: RetryConfig
	    retry?: any;
	    // Go type: CacheConfig
	    cache?: any;
	    // Go type: InteractiveConf
	    interactive?: any;
	    // Go type: ModelConfig
	    model?: any;
	
	    static createFrom(source: any = {}) {
	        return new BehaviorConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.timeout = source["timeout"];
	        this.retry = this.convertValues(source["retry"], null);
	        this.cache = this.convertValues(source["cache"], null);
	        this.interactive = this.convertValues(source["interactive"], null);
	        this.model = this.convertValues(source["model"], null);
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
	export class OutputConfig {
	    format?: string;
	    schema?: Record<string, any>;
	
	    static createFrom(source: any = {}) {
	        return new OutputConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.format = source["format"];
	        this.schema = source["schema"];
	    }
	}
	export class ContextReq {
	    requiresProject?: boolean;
	    requiresGit?: boolean;
	    requiresPackageJson?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new ContextReq(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.requiresProject = source["requiresProject"];
	        this.requiresGit = source["requiresGit"];
	        this.requiresPackageJson = source["requiresPackageJson"];
	    }
	}
	export class ArgumentDef {
	    name: string;
	    type: string;
	    description?: string;
	    required?: boolean;
	    default?: any;
	    enum?: string[];
	
	    static createFrom(source: any = {}) {
	        return new ArgumentDef(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.type = source["type"];
	        this.description = source["description"];
	        this.required = source["required"];
	        this.default = source["default"];
	        this.enum = source["enum"];
	    }
	}
	export class InputConfig {
	    arguments?: ArgumentDef[];
	    // Go type: ContextReq
	    context?: any;
	
	    static createFrom(source: any = {}) {
	        return new InputConfig(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.arguments = this.convertValues(source["arguments"], ArgumentDef);
	        this.context = this.convertValues(source["context"], null);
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
	export class BashCommands {
	    allowed?: string[];
	    denied?: string[];
	
	    static createFrom(source: any = {}) {
	        return new BashCommands(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.allowed = source["allowed"];
	        this.denied = source["denied"];
	    }
	}
	export class ToolPermissions {
	    allowed?: string[];
	    denied?: string[];
	    // Go type: BashCommands
	    bashCommands?: any;
	
	    static createFrom(source: any = {}) {
	        return new ToolPermissions(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.allowed = source["allowed"];
	        this.denied = source["denied"];
	        this.bashCommands = this.convertValues(source["bashCommands"], null);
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
	export class NetworkPermissions {
	    allowedHosts?: string[];
	    deniedHosts?: string[];
	
	    static createFrom(source: any = {}) {
	        return new NetworkPermissions(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.allowedHosts = source["allowedHosts"];
	        this.deniedHosts = source["deniedHosts"];
	    }
	}
	export class FilesystemPermissions {
	    read?: string[];
	    write?: string[];
	    deny?: string[];
	
	    static createFrom(source: any = {}) {
	        return new FilesystemPermissions(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.read = source["read"];
	        this.write = source["write"];
	        this.deny = source["deny"];
	    }
	}
	export class Skill {
	    name: string;
	    version: string;
	    description: string;
	    displayName?: string;
	    author?: string;
	    authorEmail?: string;
	    authorUrl?: string;
	    license?: string;
	    repository?: string;
	    homepage?: string;
	    keywords?: string[];
	    category?: string;
	    subcategory?: string;
	    type?: string;
	    difficulty?: string;
	    audience?: string[];
	    minVersion?: string;
	    maxVersion?: string;
	    platforms?: string[];
	    languages?: string[];
	    frameworks?: string[];
	    disableModelInvocation?: boolean;
	    userInvocable?: boolean;
	    argumentHint?: string;
	    context?: string;
	    agent?: string;
	    model?: string;
	    // Go type: FilesystemPermissions
	    filesystem?: any;
	    // Go type: NetworkPermissions
	    network?: any;
	    // Go type: ToolPermissions
	    tools?: any;
	    // Go type: InputConfig
	    input?: any;
	    // Go type: OutputConfig
	    output?: any;
	    // Go type: BehaviorConfig
	    behavior?: any;
	    // Go type: TriggerConfig
	    triggers?: any;
	    hooks?: any;
	    // Go type: DependenciesConfig
	    dependencies?: any;
	    // Go type: MCPConfig
	    mcp?: any;
	    slug: string;
	    source: string;
	    content: string;
	    path: string;
	
	    static createFrom(source: any = {}) {
	        return new Skill(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.version = source["version"];
	        this.description = source["description"];
	        this.displayName = source["displayName"];
	        this.author = source["author"];
	        this.authorEmail = source["authorEmail"];
	        this.authorUrl = source["authorUrl"];
	        this.license = source["license"];
	        this.repository = source["repository"];
	        this.homepage = source["homepage"];
	        this.keywords = source["keywords"];
	        this.category = source["category"];
	        this.subcategory = source["subcategory"];
	        this.type = source["type"];
	        this.difficulty = source["difficulty"];
	        this.audience = source["audience"];
	        this.minVersion = source["minVersion"];
	        this.maxVersion = source["maxVersion"];
	        this.platforms = source["platforms"];
	        this.languages = source["languages"];
	        this.frameworks = source["frameworks"];
	        this.disableModelInvocation = source["disableModelInvocation"];
	        this.userInvocable = source["userInvocable"];
	        this.argumentHint = source["argumentHint"];
	        this.context = source["context"];
	        this.agent = source["agent"];
	        this.model = source["model"];
	        this.filesystem = this.convertValues(source["filesystem"], null);
	        this.network = this.convertValues(source["network"], null);
	        this.tools = this.convertValues(source["tools"], null);
	        this.input = this.convertValues(source["input"], null);
	        this.output = this.convertValues(source["output"], null);
	        this.behavior = this.convertValues(source["behavior"], null);
	        this.triggers = this.convertValues(source["triggers"], null);
	        this.hooks = source["hooks"];
	        this.dependencies = this.convertValues(source["dependencies"], null);
	        this.mcp = this.convertValues(source["mcp"], null);
	        this.slug = source["slug"];
	        this.source = source["source"];
	        this.content = source["content"];
	        this.path = source["path"];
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
	export class SkillInfo {
	    name: string;
	    version: string;
	    description: string;
	    displayName?: string;
	    author?: string;
	    authorEmail?: string;
	    authorUrl?: string;
	    license?: string;
	    repository?: string;
	    homepage?: string;
	    keywords?: string[];
	    category?: string;
	    subcategory?: string;
	    type?: string;
	    difficulty?: string;
	    audience?: string[];
	    minVersion?: string;
	    maxVersion?: string;
	    platforms?: string[];
	    languages?: string[];
	    frameworks?: string[];
	    disableModelInvocation?: boolean;
	    userInvocable?: boolean;
	    argumentHint?: string;
	    context?: string;
	    agent?: string;
	    model?: string;
	    // Go type: FilesystemPermissions
	    filesystem?: any;
	    // Go type: NetworkPermissions
	    network?: any;
	    // Go type: ToolPermissions
	    tools?: any;
	    // Go type: InputConfig
	    input?: any;
	    // Go type: OutputConfig
	    output?: any;
	    // Go type: BehaviorConfig
	    behavior?: any;
	    // Go type: TriggerConfig
	    triggers?: any;
	    hooks?: any;
	    // Go type: DependenciesConfig
	    dependencies?: any;
	    // Go type: MCPConfig
	    mcp?: any;
	    slug: string;
	    source: string;
	    autoLoad?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SkillInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.version = source["version"];
	        this.description = source["description"];
	        this.displayName = source["displayName"];
	        this.author = source["author"];
	        this.authorEmail = source["authorEmail"];
	        this.authorUrl = source["authorUrl"];
	        this.license = source["license"];
	        this.repository = source["repository"];
	        this.homepage = source["homepage"];
	        this.keywords = source["keywords"];
	        this.category = source["category"];
	        this.subcategory = source["subcategory"];
	        this.type = source["type"];
	        this.difficulty = source["difficulty"];
	        this.audience = source["audience"];
	        this.minVersion = source["minVersion"];
	        this.maxVersion = source["maxVersion"];
	        this.platforms = source["platforms"];
	        this.languages = source["languages"];
	        this.frameworks = source["frameworks"];
	        this.disableModelInvocation = source["disableModelInvocation"];
	        this.userInvocable = source["userInvocable"];
	        this.argumentHint = source["argumentHint"];
	        this.context = source["context"];
	        this.agent = source["agent"];
	        this.model = source["model"];
	        this.filesystem = this.convertValues(source["filesystem"], null);
	        this.network = this.convertValues(source["network"], null);
	        this.tools = this.convertValues(source["tools"], null);
	        this.input = this.convertValues(source["input"], null);
	        this.output = this.convertValues(source["output"], null);
	        this.behavior = this.convertValues(source["behavior"], null);
	        this.triggers = this.convertValues(source["triggers"], null);
	        this.hooks = source["hooks"];
	        this.dependencies = this.convertValues(source["dependencies"], null);
	        this.mcp = this.convertValues(source["mcp"], null);
	        this.slug = source["slug"];
	        this.source = source["source"];
	        this.autoLoad = source["autoLoad"];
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

export namespace speech {
	
	export class AudioResult {
	    audio: string;
	    mimeType: string;
	    cached: boolean;
	
	    static createFrom(source: any = {}) {
	        return new AudioResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.audio = source["audio"];
	        this.mimeType = source["mimeType"];
	        this.cached = source["cached"];
	    }
	}
	export class SpeechModelInfo {
	    id: string;
	    name: string;
	
	    static createFrom(source: any = {}) {
	        return new SpeechModelInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	    }
	}
	export class TTSModelInfo {
	    id: string;
	    name: string;
	    description?: string;
	    provider: string;
	    selection_mode: string;
	
	    static createFrom(source: any = {}) {
	        return new TTSModelInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.provider = source["provider"];
	        this.selection_mode = source["selection_mode"];
	    }
	}
	export class TTSVoiceInfo {
	    language?: string;
	    id: string;
	    name: string;
	    description: string;
	    gender: string;
	    provider: string;
	    model_id?: string;
	
	    static createFrom(source: any = {}) {
	        return new TTSVoiceInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.language = source["language"];
	        this.id = source["id"];
	        this.name = source["name"];
	        this.description = source["description"];
	        this.gender = source["gender"];
	        this.provider = source["provider"];
	        this.model_id = source["model_id"];
	    }
	}
	export class TTSVoiceList {
	    selection_mode: string;
	    completeness: string;
	    items: TTSVoiceInfo[];
	
	    static createFrom(source: any = {}) {
	        return new TTSVoiceList(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.selection_mode = source["selection_mode"];
	        this.completeness = source["completeness"];
	        this.items = this.convertValues(source["items"], TTSVoiceInfo);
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
	export class TranscriptionResult {
	    text: string;
	    language?: string;
	    duration?: number;
	    provider: string;
	
	    static createFrom(source: any = {}) {
	        return new TranscriptionResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.text = source["text"];
	        this.language = source["language"];
	        this.duration = source["duration"];
	        this.provider = source["provider"];
	    }
	}

}

export namespace subagent {
	
	export class CancelResult {
	    conversation_id: string;
	    run_id: string;
	    status: string;
	    cancelled: boolean;
	    message?: string;
	
	    static createFrom(source: any = {}) {
	        return new CancelResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.conversation_id = source["conversation_id"];
	        this.run_id = source["run_id"];
	        this.status = source["status"];
	        this.cancelled = source["cancelled"];
	        this.message = source["message"];
	    }
	}
	export class RunListItem {
	    runId: string;
	    conversationId: string;
	    parentConversationId?: string;
	    title?: string;
	    status: string;
	    background: boolean;
	    active: boolean;
	    error?: string;
	    // Go type: time
	    createdAt: any;
	    // Go type: time
	    startedAt?: any;
	    // Go type: time
	    completedAt?: any;
	
	    static createFrom(source: any = {}) {
	        return new RunListItem(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.runId = source["runId"];
	        this.conversationId = source["conversationId"];
	        this.parentConversationId = source["parentConversationId"];
	        this.title = source["title"];
	        this.status = source["status"];
	        this.background = source["background"];
	        this.active = source["active"];
	        this.error = source["error"];
	        this.createdAt = this.convertValues(source["createdAt"], null);
	        this.startedAt = this.convertValues(source["startedAt"], null);
	        this.completedAt = this.convertValues(source["completedAt"], null);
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
	export class RunListResult {
	    runs: RunListItem[];
	    activeForUser: number;
	    activeGlobal: number;
	    maxConcurrentPerUser: number;
	    maxConcurrentGlobal: number;
	
	    static createFrom(source: any = {}) {
	        return new RunListResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.runs = this.convertValues(source["runs"], RunListItem);
	        this.activeForUser = source["activeForUser"];
	        this.activeGlobal = source["activeGlobal"];
	        this.maxConcurrentPerUser = source["maxConcurrentPerUser"];
	        this.maxConcurrentGlobal = source["maxConcurrentGlobal"];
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

export namespace terminal {
	
	export class HistoryEntry {
	    id: string;
	    command: string;
	    output: string;
	    exitCode: number;
	    // Go type: time
	    startedAt: any;
	    // Go type: time
	    endedAt: any;
	    source: string;
	
	    static createFrom(source: any = {}) {
	        return new HistoryEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.command = source["command"];
	        this.output = source["output"];
	        this.exitCode = source["exitCode"];
	        this.startedAt = this.convertValues(source["startedAt"], null);
	        this.endedAt = this.convertValues(source["endedAt"], null);
	        this.source = source["source"];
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
	export class ManagerStats {
	    totalSessions: number;
	    idleSessions: number;
	    busySessions: number;
	    maxSessions: number;
	
	    static createFrom(source: any = {}) {
	        return new ManagerStats(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.totalSessions = source["totalSessions"];
	        this.idleSessions = source["idleSessions"];
	        this.busySessions = source["busySessions"];
	        this.maxSessions = source["maxSessions"];
	    }
	}
	export class SessionInfo {
	    id: string;
	    name: string;
	    cwd: string;
	    state: string;
	    shell: string;
	    createdAt: string;
	    lastUsed: string;
	
	    static createFrom(source: any = {}) {
	        return new SessionInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.cwd = source["cwd"];
	        this.state = source["state"];
	        this.shell = source["shell"];
	        this.createdAt = source["createdAt"];
	        this.lastUsed = source["lastUsed"];
	    }
	}

}

export namespace toolinvocations {
	
	export class Detail {
	    invocationId: string;
	    callId: string;
	    name: string;
	    displayName?: string;
	    origin?: string;
	    status: string;
	    attempt: number;
	    dryRun: boolean;
	    input?: string;
	    output?: string;
	    metadata?: string;
	    inputBytes?: number;
	    outputBytes?: number;
	    inputHash?: string;
	    outputHash?: string;
	    resultAvailability: string;
	    errorKind?: string;
	    errorCode?: string;
	    errorMessage?: string;
	    retryable: boolean;
	    retryabilityKnown: boolean;
	    // Go type: time
	    queuedAt: any;
	    // Go type: time
	    startedAt?: any;
	    // Go type: time
	    completedAt?: any;
	    durationMs?: number;
	
	    static createFrom(source: any = {}) {
	        return new Detail(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.invocationId = source["invocationId"];
	        this.callId = source["callId"];
	        this.name = source["name"];
	        this.displayName = source["displayName"];
	        this.origin = source["origin"];
	        this.status = source["status"];
	        this.attempt = source["attempt"];
	        this.dryRun = source["dryRun"];
	        this.input = source["input"];
	        this.output = source["output"];
	        this.metadata = source["metadata"];
	        this.inputBytes = source["inputBytes"];
	        this.outputBytes = source["outputBytes"];
	        this.inputHash = source["inputHash"];
	        this.outputHash = source["outputHash"];
	        this.resultAvailability = source["resultAvailability"];
	        this.errorKind = source["errorKind"];
	        this.errorCode = source["errorCode"];
	        this.errorMessage = source["errorMessage"];
	        this.retryable = source["retryable"];
	        this.retryabilityKnown = source["retryabilityKnown"];
	        this.queuedAt = this.convertValues(source["queuedAt"], null);
	        this.startedAt = this.convertValues(source["startedAt"], null);
	        this.completedAt = this.convertValues(source["completedAt"], null);
	        this.durationMs = source["durationMs"];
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

export namespace updater {
	
	export class UpdateInfo {
	    available: boolean;
	    currentVersion: string;
	    latestVersion: string;
	    releaseNotes?: string;
	    releaseDate?: string;
	    downloadSize?: number;
	
	    static createFrom(source: any = {}) {
	        return new UpdateInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.available = source["available"];
	        this.currentVersion = source["currentVersion"];
	        this.latestVersion = source["latestVersion"];
	        this.releaseNotes = source["releaseNotes"];
	        this.releaseDate = source["releaseDate"];
	        this.downloadSize = source["downloadSize"];
	    }
	}

}

export namespace wailsapi {
	
	export class BuilderPreview {
	    contents: Record<string, string>;
	    name: string;
	    digest: string;
	    files: string[];
	    components: plugins.Component[];
	
	    static createFrom(source: any = {}) {
	        return new BuilderPreview(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.contents = source["contents"];
	        this.name = source["name"];
	        this.digest = source["digest"];
	        this.files = source["files"];
	        this.components = this.convertValues(source["components"], plugins.Component);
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
	export class ContextRuleList {
	    partial: boolean;
	    project: string;
	    rules: database.ContextRule[];
	
	    static createFrom(source: any = {}) {
	        return new ContextRuleList(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.partial = source["partial"];
	        this.project = source["project"];
	        this.rules = this.convertValues(source["rules"], database.ContextRule);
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
	export class ContextWindowThresholdResult {
	    above: boolean;
	    percentage: number;
	
	    static createFrom(source: any = {}) {
	        return new ContextWindowThresholdResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.above = source["above"];
	        this.percentage = source["percentage"];
	    }
	}
	export class LogSettings {
	    settings: logging.Settings;
	    overridden: boolean;
	    error: string;
	
	    static createFrom(source: any = {}) {
	        return new LogSettings(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.settings = this.convertValues(source["settings"], logging.Settings);
	        this.overridden = source["overridden"];
	        this.error = source["error"];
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
	export class PendingPermissionOrigin {
	    id: string;
	    domain: string;
	    source: string;
	
	    static createFrom(source: any = {}) {
	        return new PendingPermissionOrigin(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.domain = source["domain"];
	        this.source = source["source"];
	    }
	}
	export class PermissionMigration {
	    origins: PendingPermissionOrigin[];
	    owners: authorization.LegacyOwnerOption[];
	
	    static createFrom(source: any = {}) {
	        return new PermissionMigration(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.origins = this.convertValues(source["origins"], PendingPermissionOrigin);
	        this.owners = this.convertValues(source["owners"], authorization.LegacyOwnerOption);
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
	export class PluginJobInstallResult {
	    pending: Record<string, string>;
	    syncError?: string;
	
	    static createFrom(source: any = {}) {
	        return new PluginJobInstallResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.pending = source["pending"];
	        this.syncError = source["syncError"];
	    }
	}
	export class PluginPreview {
	    previousDisabled?: boolean;
	    hookWorkspace?: string;
	    jobChoices?: string[];
	    previousInstallationId?: string;
	    providerReplacements?: Record<string, plugins.ProviderReplacementReview>;
	    description?: string;
	    repository?: boolean;
	    authentication?: string;
	    editedMcpServers?: string[];
	    affectedMcpServers?: string[];
	    components: plugins.Component[];
	    token: string;
	    name: string;
	    version: string;
	    origin: string;
	    digest: string;
	    previousDigest: string;
	    files: string[];
	    diagnostics: string[];
	
	    static createFrom(source: any = {}) {
	        return new PluginPreview(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.previousDisabled = source["previousDisabled"];
	        this.hookWorkspace = source["hookWorkspace"];
	        this.jobChoices = source["jobChoices"];
	        this.previousInstallationId = source["previousInstallationId"];
	        this.providerReplacements = this.convertValues(source["providerReplacements"], plugins.ProviderReplacementReview, true);
	        this.description = source["description"];
	        this.repository = source["repository"];
	        this.authentication = source["authentication"];
	        this.editedMcpServers = source["editedMcpServers"];
	        this.affectedMcpServers = source["affectedMcpServers"];
	        this.components = this.convertValues(source["components"], plugins.Component);
	        this.token = source["token"];
	        this.name = source["name"];
	        this.version = source["version"];
	        this.origin = source["origin"];
	        this.digest = source["digest"];
	        this.previousDigest = source["previousDigest"];
	        this.files = source["files"];
	        this.diagnostics = source["diagnostics"];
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
	export class ProviderRemovalEntry {
	    slug: string;
	    item: plugins.ProviderRemovalItem;
	
	    static createFrom(source: any = {}) {
	        return new ProviderRemovalEntry(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.slug = source["slug"];
	        this.item = this.convertValues(source["item"], plugins.ProviderRemovalItem);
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
	export class SaveJobResult {
	    jobId: string;
	    authorizationRequired: boolean;
	    requestedEnabled: boolean;
	    targetProfileSlug?: string;
	    dynamicProfile: boolean;
	
	    static createFrom(source: any = {}) {
	        return new SaveJobResult(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.jobId = source["jobId"];
	        this.authorizationRequired = source["authorizationRequired"];
	        this.requestedEnabled = source["requestedEnabled"];
	        this.targetProfileSlug = source["targetProfileSlug"];
	        this.dynamicProfile = source["dynamicProfile"];
	    }
	}

}

export namespace workspace {
	
	export class Tab {
	    id: string;
	    type: string;
	    conversation_id?: string;
	    title: string;
	    position: number;
	    model_override?: string;
	    model_provider?: string;
	    state?: Record<string, any>;
	    content_id?: string;
	
	    static createFrom(source: any = {}) {
	        return new Tab(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.type = source["type"];
	        this.conversation_id = source["conversation_id"];
	        this.title = source["title"];
	        this.position = source["position"];
	        this.model_override = source["model_override"];
	        this.model_provider = source["model_provider"];
	        this.state = source["state"];
	        this.content_id = source["content_id"];
	    }
	}
	export class TabsState {
	    active: string;
	    items: Tab[];
	
	    static createFrom(source: any = {}) {
	        return new TabsState(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.active = source["active"];
	        this.items = this.convertValues(source["items"], Tab);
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
	export class Workspace {
	    id: string;
	    name: string;
	    default_profile?: string;
	    // Go type: time
	    created_at: any;
	    // Go type: time
	    last_used: any;
	    tabs: TabsState;
	    snapshot_epoch: string;
	    snapshot_sequence: string;
	    startup_fallback?: boolean;
	
	    static createFrom(source: any = {}) {
	        return new Workspace(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.default_profile = source["default_profile"];
	        this.created_at = this.convertValues(source["created_at"], null);
	        this.last_used = this.convertValues(source["last_used"], null);
	        this.tabs = this.convertValues(source["tabs"], TabsState);
	        this.snapshot_epoch = source["snapshot_epoch"];
	        this.snapshot_sequence = source["snapshot_sequence"];
	        this.startup_fallback = source["startup_fallback"];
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
	export class WorkspaceInfo {
	    id: string;
	    name: string;
	    path: string;
	    tab_count: number;
	    is_active: boolean;
	
	    static createFrom(source: any = {}) {
	        return new WorkspaceInfo(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.id = source["id"];
	        this.name = source["name"];
	        this.path = source["path"];
	        this.tab_count = source["tab_count"];
	        this.is_active = source["is_active"];
	    }
	}

}

