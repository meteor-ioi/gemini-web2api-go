package main

// 工具定义列表与 JSON Schema 契约
// 针对 Google 端多模态意图识别注入了前缀引导规则，防止任务退化为纯文本建议

func getToolsDefinition() []map[string]interface{} {
	return []map[string]interface{}{
		webSearchToolDef(),
		generateImageToolDef(),
		createMusicTaskToolDef(),
		getMusicStatusToolDef(),
		createVideoTaskToolDef(),
		getVideoStatusToolDef(),
	}
}

func webSearchToolDef() map[string]interface{} {
	return map[string]interface{}{
		"name": "web_search",
		"description": "Search the web via Google Gemini grounding engine and return a synthesized answer " +
			"with authoritative source citations. Use for real-time events, fact-checking, or current web information.",
		"inputSchema": map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"query": map[string]interface{}{
					"type":        "string",
					"description": "Search query or research question.",
				},
			},
			"required": []interface{}{"query"},
		},
	}
}

func generateImageToolDef() map[string]interface{} {
	return map[string]interface{}{
		"name": "generate_image",
		"description": "Generate images using Gemini's image generation engine (Nano Banana). " +
			"Returns clean lightweight HTTP image URLs instead of heavy base64 strings to protect context. " +
			"By default returns standard resolution quickly (in 2-4 seconds). " +
			"When high_quality=true or HD keywords (高清, 超清, 4K, 2.7K, etc.) are present in prompt, returns 2.7K HD upscaled images. " +
			"Supports text-to-image and image-to-image (with optional reference images to edit, restyle, or blend).",
		"inputSchema": map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"prompt": map[string]interface{}{
					"type":        "string",
					"description": "Detailed image prompt (subject, artistic style, lighting, camera angle, and composition).",
				},
				"image_urls": map[string]interface{}{
					"type":        "array",
					"items":       map[string]interface{}{"type": "string"},
					"description": "Optional list of reference image URLs (HTTP/HTTPS links or base64 data URIs).",
				},
				"image_url": map[string]interface{}{
					"type":        "string",
					"description": "Optional single reference image URL (compatibility alias for image_urls).",
				},
				"high_quality": map[string]interface{}{
					"type":        "boolean",
					"description": "Whether to generate a high-definition (2.7K HD upscaled) image. Default is false (fast standard resolution). Set to true when high resolution or 4K/2.7K quality is needed.",
				},
				"hd": map[string]interface{}{
					"type":        "boolean",
					"description": "Alias for high_quality.",
				},
			},
			"required": []interface{}{"prompt"},
		},
	}
}

func createMusicTaskToolDef() map[string]interface{} {
	return map[string]interface{}{
		"name": "create_music_task",
		"description": "Create an asynchronous music generation task using Google DeepMind Lyria. " +
			"Instantly returns a job_id without blocking. Recommended over synchronous generation to prevent 60s/100s HTTP timeouts in clients. " +
			"Use 'get_music_status' with the returned job_id to poll progress and retrieve the final audio URL.",
		"inputSchema": map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"prompt": map[string]interface{}{
					"type":        "string",
					"description": "Music generation prompt. Best practice: begin with 'Create instrumental music:' or 'Generate music:', followed by genre, instruments, BPM, and mood.",
				},
			},
			"required": []interface{}{"prompt"},
		},
	}
}

func getMusicStatusToolDef() map[string]interface{} {
	return map[string]interface{}{
		"name": "get_music_status",
		"description": "Poll the status of an asynchronous music generation task previously submitted via 'create_music_task'. " +
			"When completed (status: 'succeeded'), returns the playable audio streaming HTTP link and markdown embed tag.",
		"inputSchema": map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"job_id": map[string]interface{}{
					"type":        "string",
					"description": "The job ID returned from 'create_music_task'.",
				},
				"id": map[string]interface{}{
					"type":        "string",
					"description": "Alias for job_id.",
				},
			},
			"required": []interface{}{"job_id"},
		},
	}
}

func createVideoTaskToolDef() map[string]interface{} {
	return map[string]interface{}{
		"name": "create_video_task",
		"description": "Submit an asynchronous video generation task using Google Veo. " +
			"Returns immediately with a job_id. Supports text-to-video and image-to-video (using input_reference as the first frame). " +
			"Requires a Pro/Paid account on the backend. Use 'get_video_status' to poll for completion.",
		"inputSchema": map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"prompt": map[string]interface{}{
					"type":        "string",
					"description": "Detailed video prompt (scene description, subjects, camera movement, lighting). Best practice: start with 'Generate a video of:'.",
				},
				"size": map[string]interface{}{
					"type":        "string",
					"enum":        []interface{}{"1280x720", "720x1280"},
					"description": "Video aspect ratio: '1280x720' (landscape 16:9) or '720x1280' (portrait 9:16). Default is '1280x720'.",
				},
				"input_reference": map[string]interface{}{
					"type":        "string",
					"description": "Optional starting image (HTTP URL or base64 data URI) to use as the first frame.",
				},
				"image_url": map[string]interface{}{
					"type":        "string",
					"description": "Alias for input_reference.",
				},
			},
			"required": []interface{}{"prompt"},
		},
	}
}

func getVideoStatusToolDef() map[string]interface{} {
	return map[string]interface{}{
		"name": "get_video_status",
		"description": "Check the status and download link of a video generation task previously submitted via 'create_video_task'.",
		"inputSchema": map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"job_id": map[string]interface{}{
					"type":        "string",
					"description": "The task ID returned from 'create_video_task'.",
				},
				"id": map[string]interface{}{
					"type":        "string",
					"description": "Alias for job_id.",
				},
			},
			"required": []interface{}{"job_id"},
		},
	}
}
