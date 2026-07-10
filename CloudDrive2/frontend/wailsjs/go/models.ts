export namespace app {
	
	export class SyncStatus {
	    totalFiles: number;
	    syncedFiles: number;
	    uploading: number;
	    downloading: number;
	    conflict: number;
	    isRunning: boolean;
	    currentFile: string;
	    // Go type: time
	    lastSyncTime: any;
	    progress: number;
	
	    static createFrom(source: any = {}) {
	        return new SyncStatus(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.totalFiles = source["totalFiles"];
	        this.syncedFiles = source["syncedFiles"];
	        this.uploading = source["uploading"];
	        this.downloading = source["downloading"];
	        this.conflict = source["conflict"];
	        this.isRunning = source["isRunning"];
	        this.currentFile = source["currentFile"];
	        this.lastSyncTime = this.convertValues(source["lastSyncTime"], null);
	        this.progress = source["progress"];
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

